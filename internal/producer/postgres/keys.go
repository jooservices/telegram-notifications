package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jooservices/telegram-notifications/internal/producer"
)

const keyColumns = `id::text,producer_id::text,status,created_at,last_used_at,revoked_at`

func scanKey(row pgx.Row) (producer.Key, error) {
	var key producer.Key
	err := row.Scan(&key.ID, &key.ProducerID, &key.Status, &key.CreatedAt, &key.LastUsedAt, &key.RevokedAt)
	return key, err
}

func insertKey(ctx context.Context, tx pgx.Tx, producerID string, hash [32]byte, actor string) (producer.Key, error) {
	key, err := scanKey(tx.QueryRow(ctx, `INSERT INTO producer_keys(producer_id,key_hash,status) VALUES($1,$2,'active')
		RETURNING `+keyColumns, producerID, hash[:]))
	if err != nil {
		return producer.Key{}, classify(err)
	}
	return key, audit(ctx, tx, actor, "producer_key", key.ID, "issued")
}

// authenticate resolves an active key of an active producer. Recording the use is left to touchKey so the key row is not locked inside the submission transaction.
func authenticate(ctx context.Context, tx pgx.Tx, hash [32]byte) (producerID, keyID string, err error) {
	err = tx.QueryRow(ctx, `SELECT p.id::text,k.id::text FROM producer_keys k JOIN notification_producers p ON p.id=k.producer_id
		WHERE k.key_hash=$1 AND k.status='active' AND p.status='active' FOR SHARE OF p`, hash[:]).Scan(&producerID, &keyID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", producer.ErrUnauthenticated
	}
	return producerID, keyID, err
}

// touchKey records key use at most once a minute; it is best effort and never fails a request.
func (s *Store) touchKey(ctx context.Context, keyID string) {
	if keyID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	_, _ = s.pool.Exec(ctx, `UPDATE producer_keys SET last_used_at=now() WHERE id=$1 AND (last_used_at IS NULL OR last_used_at < now()-interval '1 minute')`, keyID)
}

func (s *Store) IssueKey(ctx context.Context, producerID string, hash [32]byte, actor string) (producer.Key, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return producer.Key{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var status string
	if err = tx.QueryRow(ctx, `SELECT status FROM notification_producers WHERE id=$1 FOR SHARE`, producerID).Scan(&status); err != nil {
		return producer.Key{}, classify(err)
	}
	if status != "active" {
		return producer.Key{}, producer.ErrInactive
	}
	key, err := insertKey(ctx, tx, producerID, hash, actor)
	if err != nil {
		return producer.Key{}, err
	}
	return key, tx.Commit(ctx)
}

func (s *Store) ListKeys(ctx context.Context, producerID string) ([]producer.Key, error) {
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT true FROM notification_producers WHERE id=$1`, producerID).Scan(&exists); err != nil {
		return nil, classify(err)
	}
	rows, err := s.pool.Query(ctx, `SELECT `+keyColumns+` FROM producer_keys WHERE producer_id=$1 ORDER BY created_at DESC, id`, producerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := make([]producer.Key, 0)
	for rows.Next() {
		key, err := scanKey(rows)
		if err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

func (s *Store) RevokeKey(ctx context.Context, producerID, keyID, actor string) (producer.Key, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return producer.Key{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	key, err := scanKey(tx.QueryRow(ctx, `UPDATE producer_keys SET status='revoked',revoked_at=now()
		WHERE id=$1 AND producer_id=$2 AND status='active' RETURNING `+keyColumns, keyID, producerID))
	if errors.Is(err, pgx.ErrNoRows) {
		current, readErr := scanKey(tx.QueryRow(ctx, `SELECT `+keyColumns+` FROM producer_keys WHERE id=$1 AND producer_id=$2`, keyID, producerID))
		return current, classify(readErr)
	}
	if err != nil {
		return producer.Key{}, err
	}
	// A key carried over from the single-key schema also sits in notification_producers.key_hash, where the previous
	// release would still accept it. Clear it so a revoked key stays revoked if the old binary is ever started.
	if _, err = tx.Exec(ctx, `UPDATE notification_producers p SET key_hash=NULL
		FROM producer_keys k WHERE k.id=$1 AND p.id=k.producer_id AND p.key_hash=k.key_hash`, keyID); err != nil {
		return producer.Key{}, err
	}
	if err = audit(ctx, tx, actor, "producer_key", key.ID, "revoked"); err != nil {
		return producer.Key{}, err
	}
	return key, tx.Commit(ctx)
}
