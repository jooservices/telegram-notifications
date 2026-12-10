// Package summary reads the operator dashboard: object counts, queue use, recent deliveries and items needing attention.
package summary

import (
	"context"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	producerdb "github.com/jooservices/telegram-notifications/internal/producer/postgres"
)

type Counts struct {
	Total    int `json:"total"`
	Active   int `json:"active"`
	Disabled int `json:"disabled"`
}

type Queue struct {
	Pending int `json:"pending"`
	Max     int `json:"max"`
}

// Hour is one hourly bucket of finished deliveries, keyed by completion time.
type Hour struct {
	Hour      time.Time `json:"hour"`
	Delivered int       `json:"delivered"`
	Failed    int       `json:"failed"`
	Uncertain int       `json:"uncertain"`
}

type Totals struct {
	Delivered int `json:"delivered"`
	Failed    int `json:"failed"`
	Uncertain int `json:"uncertain"`
}

// Attention names one thing the operator should look at; Detail never contains secrets or message text.
type Attention struct {
	Kind    string `json:"kind"`
	Subject string `json:"subject"`
	Detail  string `json:"detail,omitempty"`
}

type Dashboard struct {
	Producers    Counts      `json:"producers"`
	Bots         Counts      `json:"bots"`
	Destinations Counts      `json:"destinations"`
	Queue        Queue       `json:"queue"`
	Deliveries   []Hour      `json:"deliveries"`
	Totals       Totals      `json:"totals"`
	Attention    []Attention `json:"attention"`
}

// Store reads the dashboard from PostgreSQL.
type Store struct {
	pool       *pgxpool.Pool
	maxPending int
}

func New(pool *pgxpool.Pool, maxPending int) *Store {
	return &Store{pool: pool, maxPending: maxPending}
}

func (s *Store) counts(ctx context.Context, table string) (Counts, error) {
	var c Counts
	err := s.pool.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE status='active'),count(*) FILTER (WHERE status='disabled') FROM `+table).
		Scan(&c.Total, &c.Active, &c.Disabled)
	return c, err
}

func (s *Store) Dashboard(ctx context.Context) (Dashboard, error) {
	d := Dashboard{Queue: Queue{Max: s.maxPending}, Deliveries: []Hour{}, Attention: []Attention{}}
	var err error
	if d.Producers, err = s.counts(ctx, "notification_producers"); err != nil {
		return Dashboard{}, err
	}
	if d.Bots, err = s.counts(ctx, "telegram_bots"); err != nil {
		return Dashboard{}, err
	}
	if d.Destinations, err = s.counts(ctx, "telegram_destinations"); err != nil {
		return Dashboard{}, err
	}
	if err = s.pool.QueryRow(ctx, `SELECT count(*) FROM notification_outbox WHERE `+producerdb.PendingWhere).Scan(&d.Queue.Pending); err != nil {
		return Dashboard{}, err
	}
	if err = s.hours(ctx, &d); err != nil {
		return Dashboard{}, err
	}
	if d.Attention, err = s.attention(ctx, d.Totals.Uncertain); err != nil {
		return Dashboard{}, err
	}
	return d, nil
}

func (s *Store) hours(ctx context.Context, d *Dashboard) error {
	hours, err := collect(ctx, s.pool, pgx.RowToStructByPos[Hour], `SELECT h,
		count(o.id) FILTER (WHERE o.status='delivered'),count(o.id) FILTER (WHERE o.status='failed'),count(o.id) FILTER (WHERE o.status='uncertain')
		FROM generate_series(date_trunc('hour',now())-interval '23 hours',date_trunc('hour',now()),interval '1 hour') h
		LEFT JOIN notification_outbox o ON o.completed_at>=h AND o.completed_at<h+interval '1 hour' AND o.status IN ('delivered','failed','uncertain')
		GROUP BY h ORDER BY h`)
	if err != nil {
		return err
	}
	for _, hour := range hours {
		d.Totals.Delivered += hour.Delivered
		d.Totals.Failed += hour.Failed
		d.Totals.Uncertain += hour.Uncertain
	}
	d.Deliveries = hours
	return nil
}

func (s *Store) attention(ctx context.Context, uncertain int) ([]Attention, error) {
	disabled, err := collect(ctx, s.pool, func(row pgx.CollectableRow) (Attention, error) {
		var name string
		err := row.Scan(&name)
		return Attention{Kind: "destination_disabled", Subject: name, Detail: "Channel is disabled and needs validation"}, err
	}, `SELECT coalesce(nullif(d.label,''),d.chat_id) FROM telegram_destinations d JOIN telegram_bots b ON b.id=d.bot_id
		WHERE d.status='disabled' AND b.status='active' ORDER BY d.updated_at DESC LIMIT 5`)
	if err != nil {
		return nil, err
	}
	quota, err := collect(ctx, s.pool, func(row pgx.CollectableRow) (Attention, error) {
		var name string
		var used, limit int
		err := row.Scan(&name, &used, &limit)
		return Attention{Kind: "quota_high", Subject: name, Detail: "Used " + strconv.Itoa(used) + " of " + strconv.Itoa(limit) + " today"}, err
	}, `SELECT p.name,st.usage_count,q.quota FROM producer_rate_state st
		JOIN notification_producers p ON p.id=st.producer_id
		JOIN LATERAL (SELECT CASE WHEN l.producer_id IS NULL THEN d.daily_quota ELSE l.daily_quota END AS quota
			FROM producer_limit_defaults d LEFT JOIN producer_limits l ON l.producer_id=st.producer_id) q ON q.quota IS NOT NULL
		WHERE st.usage_day=(now() AT TIME ZONE 'utc')::date AND st.usage_count*10>=q.quota*9 ORDER BY p.name LIMIT 5`)
	if err != nil {
		return nil, err
	}
	items := append(disabled, quota...)
	if uncertain > 0 {
		items = append(items, Attention{Kind: "uncertain", Subject: strconv.Itoa(uncertain), Detail: "Deliveries ended uncertain in the last 24 hours; they are never resent automatically"})
	}
	return items, nil
}

// collect runs one query and scans every row with scan; a failure at any point is returned once.
func collect[T any](ctx context.Context, pool *pgxpool.Pool, scan pgx.RowToFunc[T], query string) ([]T, error) {
	rows, err := pool.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scan)
}
