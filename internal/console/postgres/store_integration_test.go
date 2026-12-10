//go:build integration

package postgres

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jooservices/telegram-notifications/internal/console"
	registrydb "github.com/jooservices/telegram-notifications/internal/registry/postgres"
)

func isolated(t *testing.T) (*Store, *pgxpool.Pool) {
	t.Helper()
	dsn := os.Getenv("JOOTN_TEST_DATABASE_URL")
	if dsn == "" {
		t.Fatal("JOOTN_TEST_DATABASE_URL is required")
	}
	admin, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	schema := fmt.Sprintf("jootn_console_%d", time.Now().UnixNano())
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err := admin.Exec(context.Background(), "CREATE SCHEMA "+quoted); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.Exec(context.Background(), "DROP SCHEMA "+quoted+" CASCADE") })
	settings, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	settings.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(context.Background(), settings)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := registrydb.New(pool).Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	return New(pool), pool
}

func TestUsersFailuresLockAndSessions(t *testing.T) {
	store, pool := isolated(t)
	ctx := context.Background()
	if _, err := store.AccountByName(ctx, "admin"); !errors.Is(err, console.ErrNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
	if has, err := store.HasUsers(ctx); err != nil || has {
		t.Fatalf("empty table: %v %v", has, err)
	}
	if created, err := store.CreateFirstUser(ctx, "admin", "hash-1"); err != nil || !created {
		t.Fatalf("create: %v %v", created, err)
	}
	user := seededUser(t, store)
	if created, err := store.CreateFirstUser(ctx, "other", "hash-2"); err != nil || created {
		t.Fatalf("a second first user was created: %v %v", created, err)
	}
	if has, err := store.HasUsers(ctx); err != nil || !has {
		t.Fatalf("has users: %v %v", has, err)
	}
	for i := 1; i <= console.MaxFailures; i++ {
		if wait, err := store.Reserve(ctx, "admin"); err != nil || wait != 0 {
			t.Fatalf("attempt %d refused: %d %v", i, wait, err)
		}
	}
	var counted int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM console_login_failures WHERE username='admin'`).Scan(&counted)
	if counted != console.MaxFailures {
		t.Fatalf("reservations stored: %d", counted)
	}
	if wait, err := store.Reserve(ctx, "admin"); err != nil || wait < 1 || wait > console.LockSeconds {
		t.Fatalf("lock: %d %v", wait, err)
	}
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM console_login_failures WHERE username='admin'`).Scan(&counted)
	if counted != console.MaxFailures {
		t.Fatalf("a refused attempt must not be counted: %d", counted)
	}
	if wait, _ := store.Reserve(ctx, "someone-else"); wait != 0 {
		t.Fatal("one username's attempts locked another")
	}
	if err := store.ClearFailures(ctx, "admin"); err != nil {
		t.Fatal(err)
	}
	if wait, _ := store.Reserve(ctx, "admin"); wait != 0 {
		t.Fatal("lock survived a successful sign-in")
	}
	// Attempts under other usernames never lock this one: that would let anyone lock every operator out.
	if _, err := pool.Exec(ctx, `INSERT INTO console_login_failures(username) SELECT 'guess' || g FROM generate_series(1,300) g`); err != nil {
		t.Fatal(err)
	}
	if wait, err := store.Reserve(ctx, "fresh-name"); err != nil || wait != 0 {
		t.Fatalf("an unrelated username was locked: %d %v", wait, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE console_login_failures SET at = now() - interval '11 minutes'`); err != nil {
		t.Fatal(err)
	}
	if wait, err := store.Reserve(ctx, "x"); err != nil || wait != 0 {
		t.Fatalf("expired attempts still lock: %d %v", wait, err)
	}
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM console_login_failures`).Scan(&counted)
	if counted != 1 {
		t.Fatalf("old attempts were not dropped: %d", counted)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM console_login_failures`); err != nil {
		t.Fatal(err)
	}
	first, second := [32]byte{1}, [32]byte{2}
	if err := store.CreateSession(ctx, user.ID, "hash-1", first, time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateSession(ctx, user.ID, "hash-1", second, time.Hour); err != nil {
		t.Fatal(err)
	}
	if got, err := store.SessionUser(ctx, first, time.Hour); err != nil || got.Username != "admin" || got.ID != user.ID {
		t.Fatalf("session user: %+v %v", got, err)
	}
	if _, err := store.SessionUser(ctx, [32]byte{9}, time.Hour); !errors.Is(err, console.ErrNotFound) {
		t.Fatalf("unknown session: %v", err)
	}
	var before, after time.Time
	_ = pool.QueryRow(ctx, `SELECT expires_at FROM console_sessions WHERE token_hash=$1`, first[:]).Scan(&before)
	if _, err := store.SessionUser(ctx, first, 5*time.Hour); err != nil {
		t.Fatal(err)
	}
	_ = pool.QueryRow(ctx, `SELECT expires_at FROM console_sessions WHERE token_hash=$1`, first[:]).Scan(&after)
	if !after.After(before) {
		t.Fatal("using a session did not extend it")
	}
	if _, err := pool.Exec(ctx, `UPDATE console_sessions SET expires_at=now()-interval '1 second' WHERE token_hash=$1`, second[:]); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SessionUser(ctx, second, time.Hour); !errors.Is(err, console.ErrNotFound) {
		t.Fatalf("expired session accepted: %v", err)
	}
	third := [32]byte{3}
	if err := store.CreateSession(ctx, user.ID, "hash-1", third, time.Hour); err != nil {
		t.Fatal(err)
	}
	var expired int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM console_sessions WHERE token_hash=$1`, second[:]).Scan(&expired)
	if expired != 0 {
		t.Fatal("expired session was not removed")
	}
	if err := store.CreateSession(ctx, user.ID, "stale-hash", [32]byte{7}, time.Hour); !errors.Is(err, console.ErrNotFound) {
		t.Fatalf("a session for a replaced password was stored: %v", err)
	}
	if err := store.SetPassword(ctx, user.ID, "hash-1", "hash-new", first); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SessionUser(ctx, third, time.Hour); !errors.Is(err, console.ErrNotFound) {
		t.Fatalf("other session survived a password change: %v", err)
	}
	if _, err := store.SessionUser(ctx, first, time.Hour); err != nil {
		t.Fatalf("kept session ended: %v", err)
	}
	if err := store.SetPassword(ctx, user.ID, "hash-1", "hash-again", first); !errors.Is(err, console.ErrNotFound) {
		t.Fatalf("a change authorised against a replaced password was applied: %v", err)
	}
	if account, _ := store.AccountByName(ctx, "admin"); account.PasswordHash != "hash-new" {
		t.Fatalf("stale change overwrote the password: %q", account.PasswordHash)
	}
	if err := store.DeleteSession(ctx, first); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SessionUser(ctx, first, time.Hour); !errors.Is(err, console.ErrNotFound) {
		t.Fatalf("deleted session accepted: %v", err)
	}
}

func TestStoreFailures(t *testing.T) {
	store, pool := isolated(t)
	ctx := context.Background()
	_, _ = store.CreateFirstUser(ctx, "admin", "hash")
	user := seededUser(t, store)
	if _, err := pool.Exec(ctx, `DROP TABLE console_sessions`); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateSession(ctx, user.ID, "hash", [32]byte{1}, time.Hour); err == nil {
		t.Fatal("session created without its table")
	}
	if err := store.SetPassword(ctx, user.ID, "hash", "new", [32]byte{1}); err == nil {
		t.Fatal("password changed although sessions could not be ended")
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE console_users RENAME COLUMN password_hash TO secret`); err != nil {
		t.Fatal(err)
	}
	if err := store.SetPassword(ctx, user.ID, "hash", "new", [32]byte{1}); err == nil {
		t.Fatal("password changed in a broken user table")
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE console_users RENAME COLUMN secret TO password_hash`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `CREATE TABLE console_sessions (token_hash bytea PRIMARY KEY, user_id uuid, created_at timestamptz DEFAULT now(), expires_at timestamptz NOT NULL CHECK (expires_at < now()))`); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateSession(ctx, user.ID, "hash", [32]byte{1}, time.Hour); err == nil {
		t.Fatal("insert failure ignored")
	}
	pool.Close()
	if _, err := store.AccountByName(ctx, "admin"); err == nil {
		t.Fatal("closed pool: account")
	}
	if _, err := store.HasUsers(ctx); err == nil {
		t.Fatal("closed pool: has users")
	}
	if _, err := store.CreateFirstUser(ctx, "other", "h"); err == nil {
		t.Fatal("closed pool: create")
	}
	if err := store.ClearFailures(ctx, "admin"); err == nil {
		t.Fatal("closed pool: clear")
	}
	if _, err := store.Reserve(ctx, "admin"); err == nil {
		t.Fatal("closed pool: reserve")
	}
	if _, err := store.SessionUser(ctx, [32]byte{1}, time.Hour); err == nil || errors.Is(err, console.ErrNotFound) {
		t.Fatalf("closed pool: session %v", err)
	}
	if err := store.DeleteSession(ctx, [32]byte{1}); err == nil {
		t.Fatal("closed pool: delete")
	}
	if err := store.SetPassword(ctx, user.ID, "hash", "x", [32]byte{1}); err == nil {
		t.Fatal("closed pool: set password")
	}
}

func seededUser(t *testing.T, store *Store) console.User {
	t.Helper()
	account, err := store.AccountByName(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	return account.User
}

func TestFirstUserIsCreatedOnceWhateverTheReplicasDo(t *testing.T) {
	store, pool := isolated(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	var created atomic.Int32
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if ok, err := store.CreateFirstUser(ctx, fmt.Sprintf("admin%d", i), "hash"); err == nil && ok {
				created.Add(1)
			}
		}()
	}
	wg.Wait()
	var rows int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM console_users`).Scan(&rows)
	if created.Load() != 1 || rows != 1 {
		t.Fatalf("created=%d rows=%d, want exactly one", created.Load(), rows)
	}
}

func TestFirstUserRefusesAMalformedUsernameOnAnEmptyTable(t *testing.T) {
	store, _ := isolated(t)
	if _, err := store.CreateFirstUser(context.Background(), "Bad Name", "hash"); err == nil {
		t.Fatal("database accepted a malformed username")
	}
}

func TestFirstUserGivesUpWhenTheBootstrapLockIsHeldTooLong(t *testing.T) {
	_, pool := isolated(t)
	ctx := context.Background()
	holder, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Release()
	if _, err := holder.Exec(ctx, `SELECT pg_advisory_lock(1246642004,9)`); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = holder.Exec(ctx, `SELECT pg_advisory_unlock(1246642004,9)`) }()
	settings := pool.Config()
	settings.ConnConfig.RuntimeParams["lock_timeout"] = "100"
	impatient, err := pgxpool.NewWithConfig(ctx, settings)
	if err != nil {
		t.Fatal(err)
	}
	defer impatient.Close()
	if created, err := New(impatient).CreateFirstUser(ctx, "admin", "hash"); err == nil || created {
		t.Fatalf("created=%v err=%v: the lock wait must fail, not insert", created, err)
	}
}

// repeatableRead returns a store whose sessions default to REPEATABLE READ, as a hardened database may configure.
func repeatableRead(t *testing.T, pool *pgxpool.Pool) *Store {
	t.Helper()
	settings := pool.Config()
	settings.ConnConfig.RuntimeParams["default_transaction_isolation"] = "repeatable read"
	strict, err := pgxpool.NewWithConfig(context.Background(), settings)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(strict.Close)
	return New(strict)
}

func TestSimultaneousAttemptsCannotPassTheLimit(t *testing.T) {
	_, pool := isolated(t)
	store := repeatableRead(t, pool)
	ctx := context.Background()
	var wg sync.WaitGroup
	var allowed atomic.Int32
	for range 30 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if wait, err := store.Reserve(ctx, "admin"); err == nil && wait == 0 {
				allowed.Add(1)
			}
		}()
	}
	wg.Wait()
	if allowed.Load() != console.MaxFailures {
		t.Fatalf("%d simultaneous attempts passed, want exactly %d", allowed.Load(), console.MaxFailures)
	}
}

func TestFirstUserIsCreatedOnceUnderRepeatableRead(t *testing.T) {
	_, pool := isolated(t)
	store := repeatableRead(t, pool)
	ctx := context.Background()
	var wg sync.WaitGroup
	var created atomic.Int32
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if ok, err := store.CreateFirstUser(ctx, fmt.Sprintf("admin%d", i), "hash"); err == nil && ok {
				created.Add(1)
			}
		}()
	}
	wg.Wait()
	var rows int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM console_users`).Scan(&rows)
	if created.Load() != 1 || rows != 1 {
		t.Fatalf("created=%d rows=%d, want exactly one", created.Load(), rows)
	}
}

func TestReserveFailsClosedAtEveryStep(t *testing.T) {
	ctx := context.Background()
	t.Run("the lock cannot be taken", func(t *testing.T) {
		_, pool := isolated(t)
		holder, err := pool.Acquire(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer holder.Release()
		if _, err := holder.Exec(ctx, `SELECT pg_advisory_lock(1246642004,10)`); err != nil {
			t.Fatal(err)
		}
		defer func() { _, _ = holder.Exec(ctx, `SELECT pg_advisory_unlock(1246642004,10)`) }()
		settings := pool.Config()
		settings.ConnConfig.RuntimeParams["lock_timeout"] = "100"
		impatient, err := pgxpool.NewWithConfig(ctx, settings)
		if err != nil {
			t.Fatal(err)
		}
		defer impatient.Close()
		if wait, err := New(impatient).Reserve(ctx, "admin"); err == nil || wait != 0 {
			t.Fatalf("wait=%d err=%v: an attempt that cannot be counted must not proceed", wait, err)
		}
	})
	steps := map[string]string{
		"the throttle table is missing": `DROP TABLE console_login_failures`,
		"old attempts cannot be removed": `INSERT INTO console_login_failures(username,at) VALUES('old', now()-interval '1 hour');
			CREATE FUNCTION refuse() RETURNS trigger AS $$ BEGIN RAISE EXCEPTION 'refused'; END $$ LANGUAGE plpgsql;
			CREATE TRIGGER no_delete BEFORE DELETE ON console_login_failures FOR EACH ROW EXECUTE FUNCTION refuse()`,
		"the attempt cannot be stored": `CREATE FUNCTION refuse() RETURNS trigger AS $$ BEGIN RAISE EXCEPTION 'refused'; END $$ LANGUAGE plpgsql;
			CREATE TRIGGER no_insert BEFORE INSERT ON console_login_failures FOR EACH ROW EXECUTE FUNCTION refuse()`,
	}
	for name, statement := range steps {
		t.Run(name, func(t *testing.T) {
			store, pool := isolated(t)
			if _, err := pool.Exec(ctx, statement); err != nil {
				t.Fatal(err)
			}
			if wait, err := store.Reserve(ctx, "admin"); err == nil || wait != 0 {
				t.Fatalf("wait=%d err=%v: a failed reservation must be an error", wait, err)
			}
		})
	}
}
