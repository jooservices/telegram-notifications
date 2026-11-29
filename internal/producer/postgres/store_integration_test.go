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
	if _, err := store.Submit(ctx, [32]byte{1}, "bad-id", "hello"); err == nil {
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
		func() error { _, err := store.Submit(ctx, [32]byte{1}, destination.ID, "hello"); return err },
		func() error { _, err := store.Audit(ctx, 10); return err },
	}
	for _, check := range checks {
		if err := check(); err == nil {
			t.Fatal("closed PostgreSQL pool accepted operation")
		}
	}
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
	if _, err := store.Submit(ctx, [32]byte{1}, destination.ID, "hello"); err == nil {
		t.Fatal("missing grants table accepted submit")
	}
	if _, err := pool.Exec(ctx, `DROP TABLE notification_producers CASCADE`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Submit(ctx, [32]byte{1}, destination.ID, "hello"); err == nil {
		t.Fatal("missing producer table accepted submit")
	}
}

func TestProducerStoreRejectsMissingOutboxAndBadAuditRow(t *testing.T) {
	store, pool, _, destination, _ := fixture(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `DROP TABLE notification_outbox`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Submit(ctx, [32]byte{1}, destination.ID, "hello"); err == nil {
		t.Fatal("missing outbox accepted submit")
	}
	if _, err := pool.Exec(ctx, `DROP TABLE notification_audit`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `CREATE VIEW notification_audit AS SELECT 'not-an-id'::text AS id,'actor'::text AS actor,
		'grant'::text AS target_type,gen_random_uuid() AS target_id,'granted'::text AS action,now() AS occurred_at`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Audit(ctx, 10); err == nil {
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
		_, err := store.Submit(ctx, [32]byte{1}, destination.ID, "hello")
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
