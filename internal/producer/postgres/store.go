package postgres

import (
	"bytes"
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jooservices/telegram-notifications/internal/producer"
)

type Store struct{ pool *pgxpool.Pool }

var _ producer.Store = (*Store)(nil)

func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

func (s *Store) CreateProducer(ctx context.Context, name string, hash [32]byte, actor string) (producer.Producer, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return producer.Producer{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var record producer.Producer
	err = tx.QueryRow(ctx, `INSERT INTO notification_producers(name,key_hash,status) VALUES($1,$2,'active')
		RETURNING id::text,name,status`, name, hash[:]).Scan(&record.ID, &record.Name, &record.Status)
	if err != nil {
		return producer.Producer{}, classify(err)
	}
	if err = audit(ctx, tx, actor, "producer", record.ID, "created"); err != nil {
		return producer.Producer{}, err
	}
	return record, tx.Commit(ctx)
}

func (s *Store) GetProducer(ctx context.Context, id string) (producer.Producer, error) {
	var record producer.Producer
	err := s.pool.QueryRow(ctx, `SELECT id::text,name,status FROM notification_producers WHERE id=$1`, id).
		Scan(&record.ID, &record.Name, &record.Status)
	return record, classify(err)
}

func (s *Store) SetRetention(ctx context.Context, id string, textDays, metadataDays int, actor string) (producer.RetentionPolicy, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return producer.RetentionPolicy{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var policy producer.RetentionPolicy
	err = tx.QueryRow(ctx, `UPDATE notification_producers SET text_retention_days=$2,metadata_retention_days=$3
		WHERE id=$1 RETURNING id::text,text_retention_days,metadata_retention_days`, id, textDays, metadataDays).
		Scan(&policy.ProducerID, &policy.TextDays, &policy.MetadataDays)
	if err != nil {
		return producer.RetentionPolicy{}, classify(err)
	}
	if err := audit(ctx, tx, actor, "producer", id, "retention_updated"); err != nil {
		return producer.RetentionPolicy{}, err
	}
	return policy, tx.Commit(ctx)
}

func (s *Store) DisableProducer(ctx context.Context, id, actor string) (producer.Producer, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return producer.Producer{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var record producer.Producer
	err = tx.QueryRow(ctx, `UPDATE notification_producers SET status='disabled' WHERE id=$1 AND status='active'
		RETURNING id::text,name,status`, id).Scan(&record.ID, &record.Name, &record.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return s.GetProducer(ctx, id)
	}
	if err != nil {
		return producer.Producer{}, classify(err)
	}
	if err = audit(ctx, tx, actor, "producer", id, "disabled"); err != nil {
		return producer.Producer{}, err
	}
	return record, tx.Commit(ctx)
}

func (s *Store) Grant(ctx context.Context, producerID, destinationID, actor string) (producer.Grant, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return producer.Grant{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var exists bool
	err = tx.QueryRow(ctx, `SELECT true FROM notification_producers WHERE id=$1 AND status='active' FOR SHARE`, producerID).Scan(&exists)
	if errors.Is(err, pgx.ErrNoRows) {
		return producer.Grant{}, producer.ErrForbidden
	}
	if err != nil {
		return producer.Grant{}, err
	}
	err = tx.QueryRow(ctx, `SELECT true FROM telegram_destinations d JOIN telegram_bots b ON b.id=d.bot_id
		WHERE d.id=$1 AND d.status='active' AND b.status='active' FOR SHARE OF d,b`, destinationID).Scan(&exists)
	if errors.Is(err, pgx.ErrNoRows) {
		return producer.Grant{}, producer.ErrForbidden
	}
	if err != nil {
		return producer.Grant{}, err
	}
	var record producer.Grant
	err = tx.QueryRow(ctx, `INSERT INTO notification_grants(producer_id,destination_id,status) VALUES($1,$2,'active')
		ON CONFLICT(producer_id,destination_id) DO UPDATE SET status='active',updated_at=now()
		RETURNING id::text,producer_id::text,destination_id::text,status`, producerID, destinationID).
		Scan(&record.ID, &record.ProducerID, &record.DestinationID, &record.Status)
	if err != nil {
		return producer.Grant{}, classify(err)
	}
	if err = audit(ctx, tx, actor, "grant", record.ID, "granted"); err != nil {
		return producer.Grant{}, err
	}
	return record, tx.Commit(ctx)
}

func (s *Store) GetGrant(ctx context.Context, id string) (producer.Grant, error) {
	var record producer.Grant
	err := s.pool.QueryRow(ctx, `SELECT id::text,producer_id::text,destination_id::text,status FROM notification_grants WHERE id=$1`, id).
		Scan(&record.ID, &record.ProducerID, &record.DestinationID, &record.Status)
	return record, classify(err)
}

func (s *Store) Revoke(ctx context.Context, id, actor string) (producer.Grant, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return producer.Grant{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var record producer.Grant
	err = tx.QueryRow(ctx, `UPDATE notification_grants SET status='revoked',updated_at=now()
		WHERE id=$1 AND status='active' RETURNING id::text,producer_id::text,destination_id::text,status`, id).
		Scan(&record.ID, &record.ProducerID, &record.DestinationID, &record.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return s.GetGrant(ctx, id)
	}
	if err != nil {
		return producer.Grant{}, classify(err)
	}
	if err = audit(ctx, tx, actor, "grant", id, "revoked"); err != nil {
		return producer.Grant{}, err
	}
	return record, tx.Commit(ctx)
}

func (s *Store) Audit(ctx context.Context, limit int) ([]producer.Audit, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,actor,target_type,target_id::text,action,occurred_at
		FROM notification_audit ORDER BY id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records := make([]producer.Audit, 0)
	for rows.Next() {
		var record producer.Audit
		if err := rows.Scan(&record.ID, &record.Actor, &record.TargetType, &record.TargetID, &record.Action, &record.OccurredAt); err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, rows.Err()
}

func (s *Store) Submit(ctx context.Context, request producer.Submission) (producer.Receipt, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return producer.Receipt{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var producerID string
	err = tx.QueryRow(ctx, `SELECT id::text FROM notification_producers WHERE key_hash=$1 AND status='active' FOR SHARE`, request.KeyHash[:]).Scan(&producerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return producer.Receipt{}, producer.ErrUnauthenticated
	}
	if err != nil {
		return producer.Receipt{}, err
	}
	// One transaction-scoped lock serializes idempotency lookup and capacity admission.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(1246642004,8)`); err != nil {
		return producer.Receipt{}, err
	}
	var existing producer.Receipt
	var storedHash []byte
	err = tx.QueryRow(ctx, `SELECT id::text,status,accepted_at,payload_hash,coalesce(failure_reason,'') FROM notification_outbox
		WHERE producer_id=$1 AND idempotency_key=$2`, producerID, request.IdempotencyKey).
		Scan(&existing.ID, &existing.Status, &existing.AcceptedAt, &storedHash, &existing.Reason)
	if err == nil {
		if !bytes.Equal(storedHash, request.PayloadHash[:]) {
			return producer.Receipt{}, producer.ErrIdempotency
		}
		return existing, tx.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return producer.Receipt{}, err
	}
	var allowed bool
	err = tx.QueryRow(ctx, `SELECT true FROM notification_grants g
		JOIN telegram_destinations d ON d.id=g.destination_id
		JOIN telegram_bots b ON b.id=d.bot_id
		WHERE g.producer_id=$1 AND g.destination_id=$2 AND g.status='active'
		AND d.status='active' AND b.status='active' FOR SHARE OF g,d,b`, producerID, request.DestinationID).Scan(&allowed)
	if errors.Is(err, pgx.ErrNoRows) {
		return producer.Receipt{}, producer.ErrForbidden
	}
	if err != nil {
		return producer.Receipt{}, err
	}
	var pending int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM notification_outbox
		WHERE status IN ('accepted','processing') OR (status='uncertain' AND completed_at IS NULL)`).Scan(&pending); err != nil {
		return producer.Receipt{}, err
	}
	if pending >= request.Capacity {
		return producer.Receipt{}, producer.ErrCapacity
	}
	var receipt producer.Receipt
	err = tx.QueryRow(ctx, `INSERT INTO notification_outbox(producer_id,destination_id,text,idempotency_key,payload_hash)
		VALUES($1,$2,$3,$4,$5) RETURNING id::text,status,accepted_at`, producerID, request.DestinationID, request.Text, request.IdempotencyKey, request.PayloadHash[:]).Scan(&receipt.ID, &receipt.Status, &receipt.AcceptedAt)
	if err != nil {
		return producer.Receipt{}, err
	}
	return receipt, tx.Commit(ctx)
}

func (s *Store) Receipt(ctx context.Context, hash [32]byte, id string) (producer.Receipt, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return producer.Receipt{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var producerID string
	err = tx.QueryRow(ctx, `SELECT id::text FROM notification_producers WHERE key_hash=$1 AND status='active' FOR SHARE`, hash[:]).Scan(&producerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return producer.Receipt{}, producer.ErrUnauthenticated
	}
	if err != nil {
		return producer.Receipt{}, err
	}
	var receipt producer.Receipt
	err = tx.QueryRow(ctx, `SELECT id::text,status,accepted_at,coalesce(failure_reason,'') FROM notification_outbox WHERE id=$1 AND producer_id=$2`, id, producerID).
		Scan(&receipt.ID, &receipt.Status, &receipt.AcceptedAt, &receipt.Reason)
	if err != nil {
		return producer.Receipt{}, classify(err)
	}
	return receipt, tx.Commit(ctx)
}

func (s *Store) Trace(ctx context.Context, id string) (producer.NotificationTrace, error) {
	var trace producer.NotificationTrace
	err := s.pool.QueryRow(ctx, `SELECT o.id::text,o.producer_id::text,o.destination_id::text,
		o.status,o.accepted_at,o.completed_at,o.send_attempt_count,o.telegram_message_id,
		coalesce(o.failure_reason,''),coalesce((SELECT jsonb_agg(jsonb_build_object(
			'action',a.action,'occurred_at',a.occurred_at,'send_attempt_number',a.send_attempt_number,
			'telegram_message_id',a.telegram_message_id) ORDER BY a.id)
			FROM notification_audit a WHERE a.target_type='notification' AND a.target_id=o.id),'[]'::jsonb)
		FROM notification_outbox o WHERE o.id=$1`, id).
		Scan(&trace.ID, &trace.ProducerID, &trace.DestinationID, &trace.Status,
			&trace.AcceptedAt, &trace.CompletedAt, &trace.SendAttempts,
			&trace.TelegramMessageID, &trace.Reason, &trace.Events)
	return trace, classify(err)
}

func audit(ctx context.Context, tx pgx.Tx, actor, targetType, targetID, action string) error {
	_, err := tx.Exec(ctx, `INSERT INTO notification_audit(actor,target_type,target_id,action)
		VALUES($1,$2,$3,$4)`, actor, targetType, targetID, action)
	return err
}

func classify(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return producer.ErrNotFound
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return producer.ErrDuplicate
	}
	return err
}
