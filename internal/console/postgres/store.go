package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jooservices/telegram-notifications/internal/console"
)

// Store keeps accounts and sessions in PostgreSQL; failure counting and expiry use the database clock.
type Store struct{ pool *pgxpool.Pool }

var _ console.Store = (*Store)(nil)

func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

func (s *Store) AccountByName(ctx context.Context, username string) (console.Account, error) {
	var account console.Account
	err := s.pool.QueryRow(ctx, `SELECT id::text,username,password_hash,
		CASE WHEN locked_until > now() THEN ceil(extract(epoch FROM locked_until-now()))::int ELSE 0 END
		FROM console_users WHERE username=$1`, username).
		Scan(&account.ID, &account.Username, &account.PasswordHash, &account.LockedFor)
	if errors.Is(err, pgx.ErrNoRows) {
		return console.Account{}, console.ErrNotFound
	}
	return account, err
}

func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var count int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM console_users`).Scan(&count)
	return count, err
}

func (s *Store) CreateUser(ctx context.Context, username, passwordHash string) (console.User, error) {
	var user console.User
	err := s.pool.QueryRow(ctx, `INSERT INTO console_users(username,password_hash) VALUES($1,$2) RETURNING id::text,username`,
		username, passwordHash).Scan(&user.ID, &user.Username)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return console.User{}, console.ErrDuplicate
	}
	return user, err
}

// RecordFailure counts one failure and starts the lock on the console.MaxFailures-th, in a single statement so concurrent attempts cannot skip it.
func (s *Store) RecordFailure(ctx context.Context, userID string) error {
	_, err := s.pool.Exec(ctx, `UPDATE console_users SET
		locked_until = CASE WHEN failed_attempts + 1 >= $2 THEN now() + make_interval(secs => $3) ELSE locked_until END,
		failed_attempts = CASE WHEN failed_attempts + 1 >= $2 THEN 0 ELSE failed_attempts + 1 END,
		updated_at = now() WHERE id=$1`, userID, console.MaxFailures, console.LockSeconds)
	return err
}

func (s *Store) ClearFailures(ctx context.Context, userID string) error {
	_, err := s.pool.Exec(ctx, `UPDATE console_users SET failed_attempts=0,locked_until=NULL WHERE id=$1 AND (failed_attempts<>0 OR locked_until IS NOT NULL)`, userID)
	return err
}

func (s *Store) CreateSession(ctx context.Context, userID string, tokenHash [32]byte, ttl time.Duration) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM console_sessions WHERE expires_at < now()`); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO console_sessions(token_hash,user_id,expires_at) VALUES($1,$2,now()+make_interval(secs => $3))`,
		tokenHash[:], userID, ttl.Seconds())
	return err
}

func (s *Store) SessionUser(ctx context.Context, tokenHash [32]byte, ttl time.Duration) (console.User, error) {
	var user console.User
	err := s.pool.QueryRow(ctx, `WITH s AS (
			UPDATE console_sessions SET expires_at=now()+make_interval(secs => $2)
			WHERE token_hash=$1 AND expires_at > now() RETURNING user_id)
		SELECT u.id::text,u.username FROM console_users u JOIN s ON s.user_id=u.id`, tokenHash[:], ttl.Seconds()).
		Scan(&user.ID, &user.Username)
	if errors.Is(err, pgx.ErrNoRows) {
		return console.User{}, console.ErrNotFound
	}
	return user, err
}

func (s *Store) DeleteSession(ctx context.Context, tokenHash [32]byte) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM console_sessions WHERE token_hash=$1`, tokenHash[:])
	return err
}

func (s *Store) SetPassword(ctx context.Context, userID, passwordHash string, keep [32]byte) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, `UPDATE console_users SET password_hash=$2,failed_attempts=0,locked_until=NULL,updated_at=now() WHERE id=$1`, userID, passwordHash); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM console_sessions WHERE user_id=$1 AND token_hash<>$2`, userID, keep[:]); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
