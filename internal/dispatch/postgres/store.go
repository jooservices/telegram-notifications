package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jooservices/telegram-notifications/internal/dispatch"
)

type Store struct {
	pool        *pgxpool.Pool
	dedup       bool
	maxAttempts int
}

var _ dispatch.Store = (*Store)(nil)

func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// NewDedup enables reclaiming ambiguous work only after an MTProto transport
// with Telegram random_id deduplication has been configured.
func NewDedup(pool *pgxpool.Pool, maxAttempts int) *Store {
	return &Store{pool: pool, dedup: true, maxAttempts: maxAttempts}
}

func (s *Store) Claim(ctx context.Context, limit int, lease time.Duration) ([]dispatch.Claim, error) {
	if limit < 1 || limit > 100 || lease <= 0 || lease > 5*time.Minute {
		return nil, errors.New("invalid claim bounds")
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// A send may already have reached Telegram. Expired dispatched work is
	// visible as uncertain and must never be reclaimed without dedup proof.
	expiredIDs, err := expireDispatched(ctx, tx, s.dedup, s.maxAttempts)
	if err != nil {
		return nil, err
	}
	for _, id := range expiredIDs {
		if err := audit(ctx, tx, id, "uncertain"); err != nil {
			return nil, err
		}
	}
	if s.dedup {
		exhaustedIDs, err := expireUncertainExhausted(ctx, tx, s.maxAttempts)
		if err != nil {
			return nil, err
		}
		for _, id := range exhaustedIDs {
			if err := audit(ctx, tx, id, "uncertain_exhausted"); err != nil {
				return nil, err
			}
		}
	}
	claims, err := claimDue(ctx, tx, limit, lease, s.dedup, s.maxAttempts)
	if err != nil {
		return nil, err
	}
	for index := range claims {
		if err := tx.QueryRow(ctx, `SELECT b.token_ciphertext,b.id::text FROM telegram_destinations d
			JOIN telegram_bots b ON b.id=d.bot_id WHERE d.id=$1`, claims[index].DestinationID).
			Scan(&claims[index].BotSecret, &claims[index].BotID); err != nil {
			return nil, err
		}
		if err := audit(ctx, tx, claims[index].ID, "claimed"); err != nil {
			return nil, err
		}
	}
	return claims, tx.Commit(ctx)
}

func expireDispatched(ctx context.Context, tx pgx.Tx, dedup bool, maxAttempts int) ([]string, error) {
	rows, err := tx.Query(ctx, `WITH due AS (
		SELECT id FROM notification_outbox WHERE status='processing'
		AND lease_until<=now() AND dispatch_started_at IS NOT NULL
		AND ($1::boolean OR telegram_transport='bot_api')
		ORDER BY lease_until,id FOR UPDATE SKIP LOCKED LIMIT 100)
		UPDATE notification_outbox o SET status='uncertain',
		delivery_uncertain=CASE WHEN o.telegram_transport='mtproto' THEN true ELSE o.delivery_uncertain END,
		completed_at=CASE WHEN $1::boolean AND o.telegram_transport='mtproto'
			AND o.telegram_random_id IS NOT NULL AND o.send_attempt_count<$2 THEN NULL ELSE now() END,
		next_attempt_at=clock_timestamp()+interval '1 second',
		lease_token=NULL,lease_until=NULL FROM due WHERE o.id=due.id RETURNING o.id::text`, dedup, maxAttempts)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func expireUncertainExhausted(ctx context.Context, tx pgx.Tx, maxAttempts int) ([]string, error) {
	rows, err := tx.Query(ctx, `WITH due AS (
		SELECT id FROM notification_outbox WHERE status='uncertain' AND completed_at IS NULL
		AND telegram_transport='mtproto' AND send_attempt_count >= $1
		ORDER BY accepted_at,id FOR UPDATE SKIP LOCKED LIMIT 100)
		UPDATE notification_outbox o SET completed_at=clock_timestamp()
		FROM due WHERE o.id=due.id RETURNING o.id::text`, maxAttempts)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func claimDue(ctx context.Context, tx pgx.Tx, limit int, lease time.Duration, dedup bool, maxAttempts int) ([]dispatch.Claim, error) {
	rows, err := tx.Query(ctx, `WITH due AS (
		SELECT id FROM notification_outbox WHERE
		(status='accepted' AND next_attempt_at<=clock_timestamp()
			AND ($3::boolean OR telegram_transport='bot_api'))
		OR (status='uncertain' AND $3::boolean AND telegram_transport='mtproto'
			AND telegram_random_id IS NOT NULL AND completed_at IS NULL
			AND send_attempt_count < $4 AND next_attempt_at<=clock_timestamp())
		OR (status='processing' AND lease_until<=now() AND dispatch_started_at IS NULL
			AND ($3::boolean OR telegram_transport='bot_api'))
		ORDER BY accepted_at,id FOR UPDATE SKIP LOCKED LIMIT $1)
		UPDATE notification_outbox o SET status='processing',lease_token=gen_random_uuid(),
		lease_until=now()+($2::double precision * interval '1 second'),attempt_count=attempt_count+1,
		dispatch_started_at=NULL,
		telegram_transport=CASE WHEN $3::boolean THEN 'mtproto' ELSE o.telegram_transport END,
		telegram_random_id=COALESCE(o.telegram_random_id,
			(('x' || substr(replace(gen_random_uuid()::text, '-', ''), 1, 16))::bit(64)::bigint)),
		dispatch_chat_id=COALESCE(o.dispatch_chat_id,d.chat_id),
		dispatch_chat_type=COALESCE(o.dispatch_chat_type,d.chat_type)
		FROM due,telegram_destinations d WHERE o.id=due.id AND d.id=o.destination_id
		RETURNING o.id::text,o.lease_token::text,o.text,o.destination_id,o.attempt_count,o.lease_until,o.telegram_random_id,o.delivery_uncertain,o.dispatch_chat_id,o.dispatch_chat_type`, limit, lease.Seconds(), dedup, maxAttempts)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (dispatch.Claim, error) {
		var claim dispatch.Claim
		err := row.Scan(&claim.ID, &claim.Token, &claim.Text, &claim.DestinationID, &claim.Attempt, &claim.LeaseUntil, &claim.RandomID, &claim.WasUncertain, &claim.ChatID, &claim.ChatType)
		return claim, err
	})
}

// Reserve serializes bot and destination slots across every worker replica.
// It releases an unstarted claim when either slot is not due.
func (s *Store) Reserve(ctx context.Context, claim dispatch.Claim, botInterval, destinationInterval time.Duration) (bool, error) {
	if botInterval < 0 || destinationInterval < 0 || botInterval > time.Minute || destinationInterval > time.Minute {
		return false, errors.New("invalid pace interval")
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(1246642004,11)`); err != nil {
		return false, err
	}
	var active bool
	err = tx.QueryRow(ctx, `SELECT true FROM notification_outbox WHERE id=$1 AND lease_token=$2
		AND status='processing' AND lease_until>clock_timestamp() AND dispatch_started_at IS NULL FOR UPDATE`, claim.ID, claim.Token).Scan(&active)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, dispatch.ErrStaleClaim
	}
	if err != nil {
		return false, err
	}
	for _, slot := range []struct{ scope, id string }{{"bot", claim.BotID}, {"destination", claim.DestinationID}} {
		if _, err := tx.Exec(ctx, `INSERT INTO notification_rate_limits(scope,entity_id,next_at)
			VALUES($1,$2,clock_timestamp()) ON CONFLICT DO NOTHING`, slot.scope, slot.id); err != nil {
			return false, err
		}
	}
	var botNext, destinationNext, now time.Time
	if err := tx.QueryRow(ctx, `SELECT b.next_at,d.next_at,clock_timestamp()
		FROM notification_rate_limits b CROSS JOIN notification_rate_limits d
		WHERE b.scope='bot' AND b.entity_id=$1 AND d.scope='destination' AND d.entity_id=$2`,
		claim.BotID, claim.DestinationID).Scan(&botNext, &destinationNext, &now); err != nil {
		return false, err
	}
	if botNext.After(now) || destinationNext.After(now) {
		due := botNext
		if destinationNext.After(due) {
			due = destinationNext
		}
		if _, err := tx.Exec(ctx, `UPDATE notification_outbox SET
			status=CASE WHEN delivery_uncertain THEN 'uncertain' ELSE 'accepted' END,
			lease_token=NULL,lease_until=NULL,next_attempt_at=$3
			WHERE id=$1 AND lease_token=$2`, claim.ID, claim.Token, due); err != nil {
			return false, err
		}
		if err := audit(ctx, tx, claim.ID, "paced"); err != nil {
			return false, err
		}
		return false, tx.Commit(ctx)
	}
	if _, err := tx.Exec(ctx, `UPDATE notification_rate_limits SET next_at=clock_timestamp()+
		(CASE WHEN scope='bot' THEN $3::double precision ELSE $4::double precision END * interval '1 second')
		WHERE (scope='bot' AND entity_id=$1) OR (scope='destination' AND entity_id=$2)`,
		claim.BotID, claim.DestinationID, botInterval.Seconds(), destinationInterval.Seconds()); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

func (s *Store) MarkDispatchStarted(ctx context.Context, claim dispatch.Claim) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var id string
	err = tx.QueryRow(ctx, `UPDATE notification_outbox SET dispatch_started_at=clock_timestamp(),
		send_attempt_count=send_attempt_count+1
		WHERE id=$1 AND lease_token=$2 AND status='processing' AND lease_until>now()
		AND dispatch_started_at IS NULL RETURNING id::text`, claim.ID, claim.Token).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return dispatch.ErrStaleClaim
	}
	if err != nil {
		return err
	}
	if err := audit(ctx, tx, id, "dispatch_started"); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// RetryAfter handles a Telegram 429, which confirms that this attempt was not sent.
// The claim, shared pacing slots, and terminal receipt change in one transaction.
func (s *Store) RetryAfter(ctx context.Context, claim dispatch.Claim, delay time.Duration, maxAttempts int) error {
	if delay <= 0 || maxAttempts < 1 || maxAttempts > 20 {
		return errors.New("invalid retry policy")
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(1246642004,11)`); err != nil {
		return err
	}
	var attempts int
	var due time.Time
	var wasUncertain bool
	err = tx.QueryRow(ctx, `SELECT send_attempt_count,clock_timestamp()+($3::double precision * interval '1 second')
		,delivery_uncertain
		FROM notification_outbox WHERE id=$1 AND lease_token=$2
		AND status='processing' AND lease_until>clock_timestamp() AND dispatch_started_at IS NOT NULL
		FOR UPDATE`, claim.ID, claim.Token, delay.Seconds()).Scan(&attempts, &due, &wasUncertain)
	if errors.Is(err, pgx.ErrNoRows) {
		return dispatch.ErrStaleClaim
	}
	if err != nil {
		return err
	}
	for _, slot := range []struct{ scope, id string }{{"bot", claim.BotID}, {"destination", claim.DestinationID}} {
		if _, err := tx.Exec(ctx, `INSERT INTO notification_rate_limits(scope,entity_id,next_at)
			VALUES($1,$2,$3) ON CONFLICT(scope,entity_id) DO UPDATE SET next_at=GREATEST(notification_rate_limits.next_at,EXCLUDED.next_at)`, slot.scope, slot.id, due); err != nil {
			return err
		}
	}
	status, action := "accepted", "retry_scheduled"
	if wasUncertain {
		status, action = "uncertain", "uncertain_retry_scheduled"
	}
	exhausted := attempts >= maxAttempts
	if exhausted {
		if wasUncertain {
			status, action = "uncertain", "uncertain_exhausted"
		} else {
			status, action = "failed", "retry_exhausted"
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE notification_outbox SET status=$3,lease_token=NULL,lease_until=NULL,
		dispatch_started_at=NULL,next_attempt_at=$4,completed_at=CASE WHEN $5::boolean THEN clock_timestamp() ELSE NULL END,
		failure_reason=CASE WHEN $3='failed' THEN 'rate_limit_exhausted' ELSE NULL END
		WHERE id=$1 AND lease_token=$2`, claim.ID, claim.Token, status, due, exhausted); err != nil {
		return err
	}
	if err := audit(ctx, tx, claim.ID, action); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Ambiguous preserves the visible uncertain state while scheduling a retry
// with the same random_id. Only a fenced MTProto claim may take this path.
func (s *Store) Ambiguous(ctx context.Context, claim dispatch.Claim, delay time.Duration, maxAttempts int) error {
	if !s.dedup || delay <= 0 || maxAttempts < 1 || maxAttempts > 20 {
		return errors.New("ambiguous retry is not configured")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var id string
	var exhausted bool
	err = tx.QueryRow(ctx, `UPDATE notification_outbox SET status='uncertain',delivery_uncertain=true,
		completed_at=CASE WHEN send_attempt_count >= $4 THEN clock_timestamp() ELSE NULL END,
		next_attempt_at=clock_timestamp()+($3::double precision * interval '1 second'),
		lease_token=NULL,lease_until=NULL
		WHERE id=$1 AND lease_token=$2 AND status='processing'
		AND lease_until>clock_timestamp() AND dispatch_started_at IS NOT NULL
		AND telegram_transport='mtproto' AND telegram_random_id=$5
		RETURNING id::text,completed_at IS NOT NULL`,
		claim.ID, claim.Token, delay.Seconds(), maxAttempts, claim.RandomID).Scan(&id, &exhausted)
	if errors.Is(err, pgx.ErrNoRows) {
		return dispatch.ErrStaleClaim
	}
	if err != nil {
		return err
	}
	action := "uncertain_retry_scheduled"
	if exhausted {
		action = "uncertain_exhausted"
	}
	if err := audit(ctx, tx, id, action); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) Complete(ctx context.Context, claim dispatch.Claim, status string, messageID int64) error {
	if (status != "delivered" && status != "failed" && status != "uncertain") ||
		(status == "delivered" && messageID <= 0) || (status != "delivered" && messageID != 0) {
		return errors.New("invalid delivery result")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var id string
	err = tx.QueryRow(ctx, `UPDATE notification_outbox SET status=$3,completed_at=now(),
		lease_token=NULL,lease_until=NULL,
		failure_reason=CASE WHEN $3='failed' THEN 'delivery_rejected' ELSE NULL END,
		telegram_message_id=CASE WHEN $3='delivered' THEN $4::bigint ELSE NULL END
		WHERE id=$1 AND lease_token=$2
		AND status='processing' AND lease_until>now() AND dispatch_started_at IS NOT NULL
		AND NOT ($3='failed' AND delivery_uncertain)
		RETURNING id::text`, claim.ID, claim.Token, status, messageID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return dispatch.ErrStaleClaim
	}
	if err != nil {
		return err
	}
	if err := auditWithMessage(ctx, tx, id, status, messageID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func audit(ctx context.Context, tx pgx.Tx, id, action string) error {
	return auditWithMessage(ctx, tx, id, action, 0)
}

func auditWithMessage(ctx context.Context, tx pgx.Tx, id, action string, messageID int64) error {
	_, err := tx.Exec(ctx, `INSERT INTO notification_audit(actor,target_type,target_id,action,send_attempt_number,telegram_message_id)
		SELECT 'worker','notification',o.id,$2,o.send_attempt_count,NULLIF($3::bigint,0)
		FROM notification_outbox o WHERE o.id=$1`, id, action, messageID)
	return err
}
