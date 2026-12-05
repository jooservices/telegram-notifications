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
	err := s.pool.QueryRow(ctx, `SELECT id::text,username,password_hash FROM console_users WHERE username=$1`, username).
		Scan(&account.ID, &account.Username, &account.PasswordHash)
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

// Throttle returns how long a sign-in must wait: until the MaxFailures-th most recent failure of this username,
// or the GlobalFailures-th most recent failure of any username, leaves the LockSeconds window.
func (s *Store) Throttle(ctx context.Context, username string) (int, error) {
	var wait int
	err := s.pool.QueryRow(ctx, `SELECT greatest(
		coalesce((SELECT ceil(extract(epoch FROM at+make_interval(secs => $3)-now()))::int FROM console_login_failures
			WHERE username=$1 AND at > now()-make_interval(secs => $3) ORDER BY at DESC OFFSET $2-1 LIMIT 1),0),
		coalesce((SELECT ceil(extract(epoch FROM at+make_interval(secs => $3)-now()))::int FROM console_login_failures
			WHERE at > now()-make_interval(secs => $3) ORDER BY at DESC OFFSET $4-1 LIMIT 1),0))`,
		username, console.MaxFailures, console.LockSeconds, console.GlobalFailures).Scan(&wait)
	return wait, err
}

// RecordFailure stores one failure and drops records too old to matter.
func (s *Store) RecordFailure(ctx context.Context, username string) error {
	_, err := s.pool.Exec(ctx, `WITH old AS (DELETE FROM console_login_failures WHERE at < now()-interval '10 minutes')
		INSERT INTO console_login_failures(username) VALUES($1)`, username)
	return err
}

func (s *Store) ClearFailures(ctx context.Context, username string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM console_login_failures WHERE username=$1`, username)
	return err
}

// CreateSession locks the user row for share while it reads the password hash, so a password change that is still
// in flight finishes first and a session made with the old password is never stored.
func (s *Store) CreateSession(ctx context.Context, userID, passwordHash string, tokenHash [32]byte, ttl time.Duration) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM console_sessions WHERE expires_at < now()`); err != nil {
		return err
	}
	created, err := s.pool.Exec(ctx, `INSERT INTO console_sessions(token_hash,user_id,expires_at)
		SELECT $1,id,now()+make_interval(secs => $4) FROM console_users WHERE id=$2 AND password_hash=$3 FOR SHARE`,
		tokenHash[:], userID, passwordHash, ttl.Seconds())
	if err == nil && created.RowsAffected() == 0 {
		return console.ErrNotFound
	}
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
	if _, err = tx.Exec(ctx, `UPDATE console_users SET password_hash=$2,updated_at=now() WHERE id=$1`, userID, passwordHash); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM console_sessions WHERE user_id=$1 AND token_hash<>$2`, userID, keep[:]); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
