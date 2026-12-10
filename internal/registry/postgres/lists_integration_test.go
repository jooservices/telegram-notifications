//go:build integration

package postgres

import (
	"context"
	"testing"

	"github.com/jooservices/telegram-notifications/internal/registry"
)

func TestListBotsAndDestinationsWithNames(t *testing.T) {
	store, pool := isolatedStore(t)
	ctx := context.Background()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	bot, err := store.CreateBot(ctx, registry.BotIdentity{TelegramID: 1, Username: "alpha"}, []byte("sealed"))
	if err != nil {
		t.Fatal(err)
	}
	named, err := store.CreateDestination(ctx, bot.ID, bot.Version, registry.ChatIdentity{ChatID: "-100", Type: "channel", Name: "ops"})
	if err != nil || named.Name != "ops" {
		t.Fatalf("named destination: %+v %v", named, err)
	}
	plain, err := store.CreateDestination(ctx, bot.ID, bot.Version, registry.ChatIdentity{ChatID: "-101", Type: "channel"})
	if err != nil || plain.Name != "" {
		t.Fatalf("unnamed destination must have no name: %+v %v", plain, err)
	}
	bots, err := store.ListBots(ctx)
	if err != nil || len(bots) != 1 || bots[0].Username != "alpha" {
		t.Fatalf("bots: %+v %v", bots, err)
	}
	destinations, err := store.ListDestinations(ctx)
	if err != nil || len(destinations) != 2 || destinations[0].BotUsername != "alpha" {
		t.Fatalf("destinations: %+v %v", destinations, err)
	}
	read, err := store.GetDestination(ctx, named.ID)
	if err != nil || read.Name != "ops" {
		t.Fatalf("get keeps the name: %+v %v", read, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE telegram_destinations SET label=repeat('x',65)`); err == nil {
		t.Fatal("database accepted an overlong name")
	}
}

func TestListFailures(t *testing.T) {
	store, pool := isolatedStore(t)
	ctx := context.Background()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	bot, _ := store.CreateBot(ctx, registry.BotIdentity{TelegramID: 1, Username: "alpha"}, []byte("sealed"))
	if _, err := store.CreateDestination(ctx, bot.ID, bot.Version, registry.ChatIdentity{ChatID: "-100", Type: "channel"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE telegram_destinations DROP CONSTRAINT telegram_destinations_version_check`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE telegram_destinations ALTER COLUMN version TYPE text USING version::text`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ListDestinations(ctx); err == nil {
		t.Fatal("destination rows with an unreadable column were accepted")
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE telegram_bots DROP CONSTRAINT telegram_bots_version_check`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE telegram_bots ALTER COLUMN version TYPE text USING version::text`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ListBots(ctx); err == nil {
		t.Fatal("bot rows with an unreadable column were accepted")
	}
	pool.Close()
	if _, err := store.ListBots(ctx); err == nil {
		t.Fatal("closed pool accepted a bot list")
	}
	if _, err := store.ListDestinations(ctx); err == nil {
		t.Fatal("closed pool accepted a destination list")
	}
}

func TestMigrationKeepsExistingProducerKeysWorking(t *testing.T) {
	store, pool := isolatedStore(t)
	ctx := context.Background()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	var producerID string
	if err := pool.QueryRow(ctx, `INSERT INTO notification_producers(name,key_hash,status) VALUES('legacy','\x0102','active') RETURNING id::text`).Scan(&producerID); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := store.Migrate(ctx); err != nil {
			t.Fatalf("migration is not repeatable: %v", err)
		}
	}
	var keys int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM producer_keys WHERE producer_id=$1 AND key_hash='\x0102' AND status='active'`, producerID).Scan(&keys); err != nil || keys != 1 {
		t.Fatalf("legacy key was not carried over exactly once: %d %v", keys, err)
	}
}

func TestReadinessNeedsEveryTableTheServiceUses(t *testing.T) {
	ctx := context.Background()
	for _, table := range []string{"notification_rate_limits", "producer_keys", "producer_limit_defaults", "producer_limits", "producer_rate_state", "console_users", "console_sessions", "console_login_failures"} {
		store, pool := isolatedStore(t)
		if err := store.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		if err := store.Ping(ctx); err != nil {
			t.Fatalf("a complete schema must be ready: %v", err)
		}
		if _, err := pool.Exec(ctx, "DROP TABLE "+table+" CASCADE"); err != nil {
			t.Fatal(err)
		}
		if err := store.Ping(ctx); err == nil {
			t.Fatalf("readiness ignored the missing table %s", table)
		}
	}
}
