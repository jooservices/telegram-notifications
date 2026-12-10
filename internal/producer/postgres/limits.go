package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jooservices/telegram-notifications/internal/producer"
)

const defaultsTarget = "00000000-0000-0000-0000-000000000000"

type queryer interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// limitSelect yields the effective policy of each producer: its own row if present, otherwise the live defaults.
const limitSelect = `SELECT p.id::text,p.name,
	coalesce(l.rate_per_minute,d.rate_per_minute),coalesce(l.burst,d.burst),
	CASE WHEN l.producer_id IS NULL THEN d.daily_quota ELSE l.daily_quota END,l.producer_id IS NOT NULL,
	coalesce((SELECT CASE WHEN usage_day=(now() AT TIME ZONE 'utc')::date THEN usage_count ELSE 0 END
		FROM producer_rate_state WHERE producer_id=p.id),0)
	FROM notification_producers p CROSS JOIN producer_limit_defaults d LEFT JOIN producer_limits l ON l.producer_id=p.id`

func scanLimits(row pgx.Row) (producer.ProducerLimits, error) {
	var item producer.ProducerLimits
	err := row.Scan(&item.ProducerID, &item.Name, &item.RatePerMinute, &item.Burst, &item.DailyQuota, &item.Custom, &item.UsedToday)
	return item, err
}

func (s *Store) ProducerLimits(ctx context.Context, producerID string) (producer.ProducerLimits, error) {
	item, err := scanLimits(s.pool.QueryRow(ctx, limitSelect+` WHERE p.id=$1`, producerID))
	return item, classify(err)
}

func (s *Store) ListProducerLimits(ctx context.Context) ([]producer.ProducerLimits, error) {
	rows, err := s.pool.Query(ctx, limitSelect+` ORDER BY p.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]producer.ProducerLimits, 0)
	for rows.Next() {
		item, err := scanLimits(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) SetProducerLimits(ctx context.Context, producerID string, limits producer.Limits, actor string) (producer.ProducerLimits, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return producer.ProducerLimits{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT true FROM notification_producers WHERE id=$1 FOR SHARE`, producerID).Scan(&exists); err != nil {
		return producer.ProducerLimits{}, classify(err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO producer_limits(producer_id,rate_per_minute,burst,daily_quota) VALUES($1,$2,$3,$4)
		ON CONFLICT(producer_id) DO UPDATE SET rate_per_minute=$2,burst=$3,daily_quota=$4,updated_at=now()`,
		producerID, limits.RatePerMinute, limits.Burst, limits.DailyQuota); err != nil {
		return producer.ProducerLimits{}, err
	}
	if err = audit(ctx, tx, actor, "producer", producerID, "limits_updated"); err != nil {
		return producer.ProducerLimits{}, err
	}
	item, err := scanLimits(tx.QueryRow(ctx, limitSelect+` WHERE p.id=$1`, producerID))
	if err != nil {
		return producer.ProducerLimits{}, err
	}
	return item, tx.Commit(ctx)
}

func (s *Store) Defaults(ctx context.Context) (producer.Limits, error) {
	var limits producer.Limits
	err := s.pool.QueryRow(ctx, `SELECT rate_per_minute,burst,daily_quota FROM producer_limit_defaults`).
		Scan(&limits.RatePerMinute, &limits.Burst, &limits.DailyQuota)
	return limits, err
}

func (s *Store) SetDefaults(ctx context.Context, limits producer.Limits, actor string) (producer.Limits, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return producer.Limits{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, `UPDATE producer_limit_defaults SET rate_per_minute=$1,burst=$2,daily_quota=$3,updated_at=now()`,
		limits.RatePerMinute, limits.Burst, limits.DailyQuota); err != nil {
		return producer.Limits{}, err
	}
	if err = audit(ctx, tx, actor, "limit_defaults", defaultsTarget, "limits_updated"); err != nil {
		return producer.Limits{}, err
	}
	return limits, tx.Commit(ctx)
}

// consumeAllowance spends one unit of the producer's allowance inside the submission transaction.
// The row lock on the counter makes the decision atomic across API replicas; a rejection rolls back.
func consumeAllowance(ctx context.Context, tx pgx.Tx, producerID string) error {
	limits, err := effectiveLimits(ctx, tx, producerID)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO producer_rate_state(producer_id,tokens,refilled_at,usage_day,usage_count)
		VALUES($1,$2,clock_timestamp(),(clock_timestamp() AT TIME ZONE 'utc')::date,0) ON CONFLICT DO NOTHING`, producerID, float64(limits.Burst)); err != nil {
		return err
	}
	var state producer.BucketState
	var today time.Time
	if err = tx.QueryRow(ctx, `WITH d AS (SELECT (clock_timestamp() AT TIME ZONE 'utc')::date AS today)
		SELECT tokens,extract(epoch FROM clock_timestamp()-refilled_at)::float8,
		CASE WHEN usage_day=d.today THEN usage_count ELSE 0 END,
		extract(epoch FROM d.today+1-(clock_timestamp() AT TIME ZONE 'utc'))::float8,d.today
		FROM producer_rate_state,d WHERE producer_id=$1 FOR UPDATE`, producerID).
		Scan(&state.Tokens, &state.ElapsedSeconds, &state.UsedToday, &state.SecondsToMidnight, &today); err != nil {
		return err
	}
	next, retry := producer.Admit(limits, state)
	if retry > 0 {
		return &producer.RateLimited{RetryAfterSeconds: retry}
	}
	// The day is the one the count above was judged against, never a fresh clock read: a midnight between the two statements must not pair the new day with yesterday's count.
	_, err = tx.Exec(ctx, `UPDATE producer_rate_state SET tokens=$2,refilled_at=clock_timestamp(),usage_day=$4,usage_count=$3
		WHERE producer_id=$1`, producerID, next.Tokens, next.UsedToday, today)
	return err
}

func effectiveLimits(ctx context.Context, q queryer, producerID string) (producer.Limits, error) {
	var limits producer.Limits
	err := q.QueryRow(ctx, `SELECT coalesce(l.rate_per_minute,d.rate_per_minute),coalesce(l.burst,d.burst),
		CASE WHEN l.producer_id IS NULL THEN d.daily_quota ELSE l.daily_quota END
		FROM producer_limit_defaults d LEFT JOIN producer_limits l ON l.producer_id=$1`, producerID).
		Scan(&limits.RatePerMinute, &limits.Burst, &limits.DailyQuota)
	if errors.Is(err, pgx.ErrNoRows) {
		return producer.Limits{}, producer.ErrNotFound
	}
	return limits, err
}
