//go:build integration

package postgres

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jooservices/telegram-notifications/internal/producer"
	"github.com/jooservices/telegram-notifications/internal/registry"
	registrydb "github.com/jooservices/telegram-notifications/internal/registry/postgres"
)

func fixture(t *testing.T) (*Store, *pgxpool.Pool, producer.Producer, registry.Destination, producer.Grant) {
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
	schema := fmt.Sprintf("jootn_producer_%d", time.Now().UnixNano())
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
	ctx := context.Background()
	registryStore := registrydb.New(pool)
	if err := registryStore.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	bot, err := registryStore.CreateBot(ctx, registry.BotIdentity{TelegramID: time.Now().UnixNano(), Username: "bot"}, []byte("encrypted-token"))
	if err != nil {
		t.Fatal(err)
	}
	destination, err := registryStore.CreateDestination(ctx, bot.ID, bot.Version, registry.ChatIdentity{ChatID: "-100123", Type: "channel"})
	if err != nil {
		t.Fatal(err)
	}
	store := New(pool)
	identity, err := store.CreateProducer(ctx, "speedtest", [32]byte{1}, "operator:test")
	if err != nil {
		t.Fatal(err)
	}
	grant, err := store.Grant(ctx, identity.ID, destination.ID, "operator:test")
	if err != nil {
		t.Fatal(err)
	}
	return store, pool, identity, destination, grant
}

func testSubmission(destinationID string) producer.Submission {
	return producer.Submission{KeyHash: [32]byte{1}, DestinationID: destinationID, Text: "hello", IdempotencyKey: "fixture-001", PayloadHash: [32]byte{2}, Capacity: 10000}
}

func TestRetryPendingUncertainCountsAgainstQueueCapacity(t *testing.T) {
	store, pool, _, destination, _ := fixture(t)
	ctx := context.Background()
	first, err := store.Submit(ctx, testSubmission(destination.ID))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE notification_outbox SET status='uncertain',
		telegram_transport='mtproto',completed_at=NULL WHERE id=$1`, first.ID); err != nil {
		t.Fatal(err)
	}
	second := testSubmission(destination.ID)
	second.IdempotencyKey = "fixture-002"
	second.PayloadHash = [32]byte{3}
	second.Capacity = 1
	if _, err := store.Submit(ctx, second); !errors.Is(err, producer.ErrCapacity) {
		t.Fatalf("retry-pending uncertainty bypassed capacity: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE notification_outbox SET completed_at=now() WHERE id=$1`, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Submit(ctx, second); err != nil {
		t.Fatalf("completed uncertain work still consumed capacity: %v", err)
	}
}

func TestRetentionPolicyWriteRollsBackOnAuditFailure(t *testing.T) {
	store, pool, identity, _, _ := fixture(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `DROP TABLE notification_audit`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetRetention(ctx, identity.ID, 7, 30, "operator:test"); err == nil {
		t.Fatal("retention change committed without audit")
	}
	var textDays, metadataDays int
	if err := pool.QueryRow(ctx, `SELECT text_retention_days,metadata_retention_days FROM notification_producers WHERE id=$1`, identity.ID).Scan(&textDays, &metadataDays); err != nil || textDays != 30 || metadataDays != 90 {
		t.Fatalf("unaudited policy persisted: %d %d %v", textDays, metadataDays, err)
	}
}

func TestRetentionPolicyWriteRejectsClosedPool(t *testing.T) {
	store, pool, identity, _, _ := fixture(t)
	pool.Close()
	if _, err := store.SetRetention(context.Background(), identity.ID, 7, 30, "operator:test"); err == nil {
		t.Fatal("closed pool accepted policy")
	}
}

func TestProducerStoreHandlesMissingAndInvalidResources(t *testing.T) {
	store, _, identity, destination, grant := fixture(t)
	ctx := context.Background()
	missing := "00000000-0000-0000-0000-000000000000"
	if _, err := store.CreateProducer(ctx, "speedtest", [32]byte{2}, "actor"); !errors.Is(err, producer.ErrDuplicate) {
		t.Fatalf("duplicate accepted: %v", err)
	}
	if _, err := store.GetProducer(ctx, missing); !errors.Is(err, producer.ErrNotFound) {
		t.Fatalf("missing producer: %v", err)
	}
	if _, err := store.DisableProducer(ctx, missing, "actor"); !errors.Is(err, producer.ErrNotFound) {
		t.Fatalf("missing disable: %v", err)
	}
	if _, err := store.DisableProducer(ctx, "bad-id", "actor"); err == nil {
		t.Fatal("invalid producer ID accepted")
	}
	if _, err := store.Grant(ctx, missing, destination.ID, "actor"); !errors.Is(err, producer.ErrForbidden) {
		t.Fatalf("unknown producer grant: %v", err)
	}
	if _, err := store.Grant(ctx, "bad-id", destination.ID, "actor"); err == nil {
		t.Fatal("invalid producer grant ID accepted")
	}
	if _, err := store.Grant(ctx, identity.ID, missing, "actor"); !errors.Is(err, producer.ErrForbidden) {
		t.Fatalf("missing destination grant: %v", err)
	}
	if _, err := store.Grant(ctx, identity.ID, "bad-id", "actor"); err == nil {
		t.Fatal("invalid destination grant ID accepted")
	}
	if _, err := store.GetGrant(ctx, missing); !errors.Is(err, producer.ErrNotFound) {
		t.Fatalf("missing grant: %v", err)
	}
	if _, err := store.Revoke(ctx, missing, "actor"); !errors.Is(err, producer.ErrNotFound) {
		t.Fatalf("missing revoke: %v", err)
	}
	if _, err := store.Revoke(ctx, "bad-id", "actor"); err == nil {
		t.Fatal("invalid revoke ID accepted")
	}
	if _, err := store.Submit(ctx, testSubmission("bad-id")); err == nil {
		t.Fatal("invalid submit destination accepted")
	}
	if value, err := store.Revoke(ctx, grant.ID, "actor"); err != nil || value.Status != "revoked" {
		t.Fatalf("revoke failed: %v", err)
	}
	if value, err := store.Revoke(ctx, grant.ID, "actor"); err != nil || value.Status != "revoked" {
		t.Fatalf("idempotent revoke failed: %v", err)
	}
	if value, err := store.DisableProducer(ctx, identity.ID, "actor"); err != nil || value.Status != "disabled" {
		t.Fatalf("disable failed: %v", err)
	}
	if value, err := store.DisableProducer(ctx, identity.ID, "actor"); err != nil || value.Status != "disabled" {
		t.Fatalf("idempotent disable failed: %v", err)
	}
}

func TestProducerStoreClosedPoolErrors(t *testing.T) {
	store, pool, identity, destination, grant := fixture(t)
	pool.Close()
	ctx := context.Background()
	checks := []func() error{
		func() error { _, err := store.CreateProducer(ctx, "another", [32]byte{2}, "actor"); return err },
		func() error { _, err := store.DisableProducer(ctx, identity.ID, "actor"); return err },
		func() error { _, err := store.Grant(ctx, identity.ID, destination.ID, "actor"); return err },
		func() error { _, err := store.Revoke(ctx, grant.ID, "actor"); return err },
		func() error { _, err := store.Submit(ctx, testSubmission(destination.ID)); return err },
		func() error {
			_, err := store.Receipt(ctx, [32]byte{1}, "00000000-0000-0000-0000-000000000000")
			return err
		},
		func() error { _, err := store.AuditByAction(ctx, 10, ""); return err },
	}
	for _, check := range checks {
		if err := check(); err == nil {
			t.Fatal("closed PostgreSQL pool accepted operation")
		}
	}
}

func TestReceiptRejectsUnknownProducerAndQueryFailure(t *testing.T) {
	store, pool, _, _, _ := fixture(t)
	ctx := context.Background()
	if _, err := store.Receipt(ctx, [32]byte{99}, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, producer.ErrUnauthenticated) {
		t.Fatalf("unknown receipt credential: %v", err)
	}
	if _, err := pool.Exec(ctx, `DROP TABLE notification_producers CASCADE`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Receipt(ctx, [32]byte{1}, "00000000-0000-0000-0000-000000000000"); err == nil {
		t.Fatal("receipt read accepted missing producer table")
	}
}

func TestSubmitReportsAdmissionLockTimeout(t *testing.T) {
	store, pool, _, destination, _ := fixture(t)
	conn, err := pool.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(context.Background(), `SELECT pg_advisory_lock(1246642004,8)`); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock(1246642004,8)`) }()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := store.Submit(ctx, testSubmission(destination.ID)); err == nil {
		t.Fatal("submission bypassed held admission lock")
	}
}

func TestCapacityAdmissionIgnoresSessionRepeatableReadDefault(t *testing.T) {
	_, pool, _, destination, _ := fixture(t)
	settings := pool.Config()
	applicationName := fmt.Sprintf("jootn_isolation_%d", time.Now().UnixNano())
	settings.ConnConfig.RuntimeParams["application_name"] = applicationName
	settings.ConnConfig.RuntimeParams["default_transaction_isolation"] = "repeatable read"
	repeatablePool, err := pgxpool.NewWithConfig(context.Background(), settings)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(repeatablePool.Close)
	store := New(repeatablePool)
	lock, err := pool.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	if _, err := lock.Exec(context.Background(), `SELECT pg_advisory_lock(1246642004,8)`); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = lock.Exec(context.Background(), `SELECT pg_advisory_unlock(1246642004,8)`) }()

	results := make(chan error, 2)
	for i := range 2 {
		request := testSubmission(destination.ID)
		request.Capacity = 1
		request.IdempotencyKey = fmt.Sprintf("isolation-%d", i)
		go func() { _, err := store.Submit(context.Background(), request); results <- err }()
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var blocked int
		err := pool.QueryRow(context.Background(), `SELECT count(*) FROM pg_stat_activity
			WHERE application_name=$1 AND wait_event_type='Lock' AND wait_event='advisory'`, applicationName).Scan(&blocked)
		if err != nil {
			t.Fatal(err)
		}
		if blocked == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("both submissions did not reach admission lock: %d", blocked)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := lock.Exec(context.Background(), `SELECT pg_advisory_unlock(1246642004,8)`); err != nil {
		t.Fatal(err)
	}
	accepted, full := 0, 0
	for range 2 {
		switch err := <-results; {
		case err == nil:
			accepted++
		case errors.Is(err, producer.ErrCapacity):
			full++
		default:
			t.Fatalf("unexpected admission result: %v", err)
		}
	}
	var count int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM notification_outbox`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if accepted != 1 || full != 1 || count != 1 {
		t.Fatalf("capacity exceeded under repeatable read default: accepted=%d full=%d rows=%d", accepted, full, count)
	}
}

func TestSubmitRollsBackCapacityQueryAndInsertFailures(t *testing.T) {
	t.Run("insert constraint", func(t *testing.T) {
		store, pool, _, destination, _ := fixture(t)
		ctx := context.Background()
		if _, err := pool.Exec(ctx, `ALTER TABLE notification_outbox ADD CONSTRAINT reject_hello CHECK(text<>'hello')`); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Submit(ctx, testSubmission(destination.ID)); err == nil {
			t.Fatal("failed insert accepted")
		}
		var count int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM notification_outbox`).Scan(&count); err != nil || count != 0 {
			t.Fatalf("failed insert persisted: %d %v", count, err)
		}
	})
	t.Run("capacity query", func(t *testing.T) {
		store, pool, _, destination, _ := fixture(t)
		ctx := context.Background()
		if _, err := pool.Exec(ctx, `DROP TABLE notification_outbox`); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `CREATE FUNCTION broken_status() RETURNS text LANGUAGE plpgsql VOLATILE AS $$ BEGIN RAISE EXCEPTION 'test failure'; END $$`); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `CREATE VIEW notification_outbox AS SELECT gen_random_uuid() AS id,
			p.id AS producer_id,'other-key'::text AS idempotency_key,'\x02'::bytea AS payload_hash,
			broken_status() AS status,now() AS accepted_at,NULL::text AS failure_reason FROM notification_producers p`); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Submit(ctx, testSubmission(destination.ID)); err == nil {
			t.Fatal("broken capacity query accepted")
		}
	})
}

func TestProducerStoreRollsBackWhenAuditUnavailable(t *testing.T) {
	store, pool, identity, destination, grant := fixture(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `DROP TABLE notification_audit`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateProducer(ctx, "another", [32]byte{2}, "actor"); err == nil {
		t.Fatal("create committed without audit")
	}
	if _, err := store.DisableProducer(ctx, identity.ID, "actor"); err == nil {
		t.Fatal("disable committed without audit")
	}
	if current, _ := store.GetProducer(ctx, identity.ID); current.Status != "active" {
		t.Fatal("disable did not roll back")
	}
	if _, err := store.Grant(ctx, identity.ID, destination.ID, "actor"); err == nil {
		t.Fatal("grant committed without audit")
	}
	if _, err := store.Revoke(ctx, grant.ID, "actor"); err == nil {
		t.Fatal("revoke committed without audit")
	}
	if current, _ := store.GetGrant(ctx, grant.ID); current.Status != "active" {
		t.Fatal("revoke did not roll back")
	}
}

func TestProducerStoreHandlesMissingTables(t *testing.T) {
	store, pool, identity, destination, _ := fixture(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `DROP TABLE notification_grants`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Grant(ctx, identity.ID, destination.ID, "actor"); err == nil {
		t.Fatal("missing grants table accepted insert")
	}
	if _, err := store.Submit(ctx, testSubmission(destination.ID)); err == nil {
		t.Fatal("missing grants table accepted submit")
	}
	if _, err := pool.Exec(ctx, `DROP TABLE notification_producers CASCADE`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Submit(ctx, testSubmission(destination.ID)); err == nil {
		t.Fatal("missing producer table accepted submit")
	}
}

func TestProducerStoreRejectsMissingOutboxAndBadAuditRow(t *testing.T) {
	store, pool, _, destination, _ := fixture(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `DROP TABLE notification_outbox`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Submit(ctx, testSubmission(destination.ID)); err == nil {
		t.Fatal("missing outbox accepted submit")
	}
	if _, err := pool.Exec(ctx, `DROP TABLE notification_audit`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `CREATE VIEW notification_audit AS SELECT 'not-an-id'::text AS id,'actor'::text AS actor,
		'grant'::text AS target_type,gen_random_uuid() AS target_id,'granted'::text AS action,now() AS occurred_at`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AuditByAction(ctx, 10, ""); err == nil {
		t.Fatal("invalid audit row accepted")
	}
}

func TestProducerSubmitWaitsForConcurrentGrantRevocation(t *testing.T) {
	store, pool, _, destination, grant := fixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `UPDATE notification_grants SET status='revoked' WHERE id=$1`, grant.ID); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		close(started)
		_, err := store.Submit(ctx, testSubmission(destination.ID))
		result <- err
	}()
	<-started
	select {
	case err := <-result:
		t.Fatalf("submit bypassed pending revocation: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if !errors.Is(err, producer.ErrForbidden) {
			t.Fatalf("revoked submission accepted: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("submission did not resume after revocation")
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM notification_outbox`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("unauthorized outbox row count=%d error=%v", count, err)
	}
}
