package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jooservices/telegram-notifications/internal/dispatch"
)

type Store struct{ pool *pgxpool.Pool }

var _ dispatch.Store = (*Store)(nil)

func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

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
	expiredIDs, err := expireDispatched(ctx, tx)
	if err != nil {
		return nil, err
	}
	for _, id := range expiredIDs {
		if err := audit(ctx, tx, id, "uncertain"); err != nil {
			return nil, err
		}
	}
	claims, err := claimDue(ctx, tx, limit, lease)
	if err != nil {
		return nil, err
	}
	for index := range claims {
		if err := tx.QueryRow(ctx, `SELECT d.chat_id,b.token_ciphertext FROM telegram_destinations d
			JOIN telegram_bots b ON b.id=d.bot_id WHERE d.id=$1`, claims[index].DestinationID).
			Scan(&claims[index].ChatID, &claims[index].BotSecret); err != nil {
			return nil, err
		}
		if err := audit(ctx, tx, claims[index].ID, "claimed"); err != nil {
			return nil, err
		}
	}
	return claims, tx.Commit(ctx)
}

func expireDispatched(ctx context.Context, tx pgx.Tx) ([]string, error) {
	rows, err := tx.Query(ctx, `WITH due AS (
		SELECT id FROM notification_outbox WHERE status='processing'
		AND lease_until<=now() AND dispatch_started_at IS NOT NULL
		ORDER BY lease_until,id FOR UPDATE SKIP LOCKED LIMIT 100)
		UPDATE notification_outbox o SET status='uncertain',completed_at=now(),
		lease_token=NULL,lease_until=NULL FROM due WHERE o.id=due.id RETURNING o.id::text`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func claimDue(ctx context.Context, tx pgx.Tx, limit int, lease time.Duration) ([]dispatch.Claim, error) {
	rows, err := tx.Query(ctx, `WITH due AS (
		SELECT id FROM notification_outbox WHERE status='accepted'
		OR (status='processing' AND lease_until<=now() AND dispatch_started_at IS NULL)
		ORDER BY accepted_at,id FOR UPDATE SKIP LOCKED LIMIT $1)
		UPDATE notification_outbox o SET status='processing',lease_token=gen_random_uuid(),
		lease_until=now()+($2::double precision * interval '1 second'),attempt_count=attempt_count+1
		FROM due WHERE o.id=due.id
		RETURNING o.id::text,o.lease_token::text,o.text,o.destination_id,o.attempt_count,o.lease_until`, limit, lease.Seconds())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (dispatch.Claim, error) {
		var claim dispatch.Claim
		err := row.Scan(&claim.ID, &claim.Token, &claim.Text, &claim.DestinationID, &claim.Attempt, &claim.LeaseUntil)
		return claim, err
	})
}

func (s *Store) MarkDispatchStarted(ctx context.Context, claim dispatch.Claim) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var id string
	err = tx.QueryRow(ctx, `UPDATE notification_outbox SET dispatch_started_at=now()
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

func (s *Store) Complete(ctx context.Context, claim dispatch.Claim, status string) error {
	if status != "delivered" && status != "failed" && status != "uncertain" {
		return errors.New("invalid delivery result")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var id string
	err = tx.QueryRow(ctx, `UPDATE notification_outbox SET status=$3,completed_at=now(),
		lease_token=NULL,lease_until=NULL WHERE id=$1 AND lease_token=$2
		AND status='processing' AND lease_until>now() AND dispatch_started_at IS NOT NULL
		RETURNING id::text`, claim.ID, claim.Token, status).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return dispatch.ErrStaleClaim
	}
	if err != nil {
		return err
	}
	if err := audit(ctx, tx, id, status); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func audit(ctx context.Context, tx pgx.Tx, id, action string) error {
	_, err := tx.Exec(ctx, `INSERT INTO notification_audit(actor,target_type,target_id,action)
		VALUES('worker','notification',$1,$2)`, id, action)
	return err
}
