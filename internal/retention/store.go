package retention

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Counts is durable cleanup evidence; it contains no notification content.
type Counts struct {
	TextPurged     int64 `json:"text_purged"`
	AuditPurged    int64 `json:"audit_purged"`
	MetadataPurged int64 `json:"metadata_purged"`
}

type Store struct{ pool *pgxpool.Pool }

func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// Run enforces each producer's retention policy in one transaction. Pending
// notifications are preserved because they have no completed_at timestamp.
func (s *Store) Run(ctx context.Context) (Counts, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return Counts{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var counts Counts
	text, err := tx.Exec(ctx, `UPDATE notification_outbox o SET text=NULL
		FROM notification_producers p WHERE o.producer_id=p.id
		AND o.completed_at IS NOT NULL AND o.status IN ('delivered','failed','uncertain')
		AND o.text IS NOT NULL
		AND o.completed_at <= now() - make_interval(days=>p.text_retention_days)`)
	if err != nil {
		return Counts{}, err
	}
	counts.TextPurged = text.RowsAffected()
	audit, err := tx.Exec(ctx, `DELETE FROM notification_audit a WHERE
		a.occurred_at <= now() - interval '90 days'
		OR (a.target_type='notification' AND EXISTS (
			SELECT 1 FROM notification_outbox o JOIN notification_producers p ON p.id=o.producer_id
			WHERE o.id=a.target_id AND o.completed_at IS NOT NULL
			AND o.status IN ('delivered','failed','uncertain')
			AND o.completed_at <= now() - make_interval(days=>p.metadata_retention_days)))`)
	if err != nil {
		return Counts{}, err
	}
	counts.AuditPurged = audit.RowsAffected()
	metadata, err := tx.Exec(ctx, `DELETE FROM notification_outbox o USING notification_producers p
		WHERE o.producer_id=p.id AND o.completed_at IS NOT NULL
		AND o.status IN ('delivered','failed','uncertain')
		AND o.completed_at <= now() - make_interval(days=>p.metadata_retention_days)`)
	if err != nil {
		return Counts{}, err
	}
	counts.MetadataPurged = metadata.RowsAffected()
	return counts, tx.Commit(ctx)
}
