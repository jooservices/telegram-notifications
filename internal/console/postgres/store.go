package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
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

func (s *Store) HasUsers(ctx context.Context) (bool, error) {
	var has bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM console_users)`).Scan(&has)
	return has, err
}

// CreateFirstUser takes an advisory lock, so two replicas starting together with different usernames cannot both pass the empty check.
func (s *Store) CreateFirstUser(ctx context.Context, username, passwordHash string) (bool, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(1246642004,9)`); err != nil {
		return false, err
	}
	created, err := tx.Exec(ctx, `INSERT INTO console_users(username,password_hash) SELECT $1,$2 WHERE NOT EXISTS (SELECT 1 FROM console_users)`, username, passwordHash)
	if err != nil {
		return false, err
	}
	return created.RowsAffected() == 1, tx.Commit(ctx)
}

// Reserve counts an attempt and tests the throttle in one critical section: the advisory lock serialises every
// reservation, so simultaneous attempts cannot all pass the check before any of them is counted. The wait is
// until the MaxFailures-th most recent attempt of this username, or the GlobalFailures-th of any username, leaves the
// LockSeconds window. The transaction is read committed whatever the session default is, so each statement sees what
// the previous holder of the lock committed.
func (s *Store) Reserve(ctx context.Context, username string) (int, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(1246642004,10)`); err != nil {
		return 0, err
	}
	var wait int
	if err = tx.QueryRow(ctx, `SELECT greatest(
		coalesce((SELECT ceil(extract(epoch FROM at+make_interval(secs => $3)-now()))::int FROM console_login_failures
			WHERE username=$1 AND at > now()-make_interval(secs => $3) ORDER BY at DESC OFFSET $2-1 LIMIT 1),0),
		coalesce((SELECT ceil(extract(epoch FROM at+make_interval(secs => $3)-now()))::int FROM console_login_failures
			WHERE at > now()-make_interval(secs => $3) ORDER BY at DESC OFFSET $4-1 LIMIT 1),0))`,
		username, console.MaxFailures, console.LockSeconds, console.GlobalFailures).Scan(&wait); err != nil {
		return 0, err
	}
	if wait > 0 {
		return wait, tx.Commit(ctx)
	}
	if _, err = tx.Exec(ctx, `DELETE FROM console_login_failures WHERE at < now()-interval '10 minutes'`); err != nil {
		return 0, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO console_login_failures(username) VALUES($1)`, username); err != nil {
		return 0, err
	}
	return 0, tx.Commit(ctx)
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

func (s *Store) SetPassword(ctx context.Context, userID, oldHash, newHash string, keep [32]byte) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	changed, err := tx.Exec(ctx, `UPDATE console_users SET password_hash=$3,updated_at=now() WHERE id=$1 AND password_hash=$2`, userID, oldHash, newHash)
	if err != nil {
		return err
	}
	if changed.RowsAffected() == 0 {
		return console.ErrNotFound
	}
	if _, err = tx.Exec(ctx, `DELETE FROM console_sessions WHERE user_id=$1 AND token_hash<>$2`, userID, keep[:]); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
