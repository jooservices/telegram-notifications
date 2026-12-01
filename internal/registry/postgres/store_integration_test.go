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
	"github.com/jooservices/telegram-notifications/internal/registry"
)

func isolatedStore(t *testing.T) (*Store, *pgxpool.Pool) {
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
	schema := fmt.Sprintf("jootn_registry_%d", time.Now().UnixNano())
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
	return New(pool), pool
}

func TestRegistryMigrationUpDownAndReadiness(t *testing.T) {
	store, pool := isolatedStore(t)
	ctx := context.Background()
	if err := store.Ping(ctx); err == nil {
		t.Fatal("unmigrated registry was ready")
	}
	for range 2 {
		if err := store.Migrate(ctx); err != nil {
			t.Fatal("idempotent migration:", err)
		}
	}
	if err := store.Ping(ctx); err != nil {
		t.Fatal("migrated registry is not ready:", err)
	}
	down, _ := migrations.ReadFile("schema_down.sql")
	if _, err := pool.Exec(ctx, string(down)); err != nil {
		t.Fatal("down migration:", err)
	}
	if err := store.Ping(ctx); err == nil {
		t.Fatal("removed registry remained ready")
	}
	pool.Close()
	if err := store.Ping(ctx); err == nil {
		t.Fatal("closed database remained ready")
	}
}

func TestTokenRotationCannotChangeTelegramBotAccount(t *testing.T) {
	store, _ := isolatedStore(t)
	ctx := context.Background()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	original := registry.BotIdentity{TelegramID: 12345, Username: "first_bot"}
	bot, err := store.CreateBot(ctx, original, []byte("old-encrypted-token"))
	if err != nil {
		t.Fatal(err)
	}
	version, err := store.BeginRotation(ctx, bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	other := registry.BotIdentity{TelegramID: 98765, Username: "another_bot"}
	if _, err := store.ActivateRotation(ctx, bot.ID, version, other, []byte("other-encrypted-token")); !errors.Is(err, registry.ErrChanged) {
		t.Fatalf("cross-account token rotation accepted: %v", err)
	}
	current, err := store.GetBot(ctx, bot.ID)
	if err != nil || current.TelegramID != original.TelegramID || current.Status != "disabled" {
		t.Fatalf("unsafe rotation changed account or reactivated bot: %+v %v", current, err)
	}
	if _, err := store.ActivateRotation(ctx, bot.ID, version, registry.BotIdentity{TelegramID: 12345, Username: "renamed_bot"}, []byte("same-account-new-token")); err != nil {
		t.Fatalf("same-account token rotation rejected: %v", err)
	}
}

func TestOutboxMigrationPreservesExistingReceipt(t *testing.T) {
	store, pool := isolatedStore(t)
	ctx := context.Background()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	var botID, destinationID, producerID, receiptID string
	if err := pool.QueryRow(ctx, `INSERT INTO telegram_bots (telegram_id, username, token_ciphertext, status)
		VALUES (12345, 'migration_bot', '\x01', 'active') RETURNING id::text`).Scan(&botID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO telegram_destinations (bot_id, chat_id, chat_type, status)
		VALUES ($1, '12345', 'private', 'active') RETURNING id::text`, botID).Scan(&destinationID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO notification_producers (name, key_hash, status)
		VALUES ('migration', '\x02', 'active') RETURNING id::text`).Scan(&producerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO notification_outbox (producer_id, destination_id, text)
		VALUES ($1, $2, 'existing') RETURNING id::text`, producerID, destinationID).Scan(&receiptID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE notification_outbox DROP COLUMN idempotency_key,
		DROP COLUMN payload_hash, DROP COLUMN lease_token, DROP COLUMN lease_until,
		DROP COLUMN dispatch_started_at, DROP COLUMN attempt_count, DROP COLUMN send_attempt_count,
		DROP COLUMN next_attempt_at, DROP COLUMN failure_reason, DROP COLUMN completed_at,
		DROP COLUMN telegram_message_id,
		DROP CONSTRAINT notification_outbox_text_check,
		DROP CONSTRAINT notification_outbox_status_check,
		ADD CONSTRAINT notification_outbox_status_check CHECK(status IN ('accepted'))`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE notification_outbox ALTER COLUMN text SET NOT NULL;
		ALTER TABLE notification_audit DROP COLUMN send_attempt_number,DROP COLUMN telegram_message_id;
		ALTER TABLE notification_producers DROP COLUMN text_retention_days,DROP COLUMN metadata_retention_days`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DROP TABLE notification_rate_limits`); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatal("upgrade prior schema:", err)
	}
	var text string
	var idempotencyKey, payloadHash *string
	var attempts, sendAttempts, rateLimitTable, textDays, metadataDays int
	var telegramMessageID *int64
	var nextAttempt time.Time
	if err := pool.QueryRow(ctx, `SELECT text, idempotency_key, encode(payload_hash, 'hex'), attempt_count,
		send_attempt_count,next_attempt_at,telegram_message_id
		FROM notification_outbox WHERE id = $1`, receiptID).
		Scan(&text, &idempotencyKey, &payloadHash, &attempts, &sendAttempts, &nextAttempt, &telegramMessageID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT text_retention_days,metadata_retention_days FROM notification_producers WHERE id=$1`, producerID).Scan(&textDays, &metadataDays); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname=current_schema() AND tablename='notification_rate_limits'`).Scan(&rateLimitTable); err != nil {
		t.Fatal(err)
	}
	if text != "existing" || idempotencyKey != nil || payloadHash != nil || attempts != 0 || sendAttempts != 0 || nextAttempt.IsZero() || telegramMessageID != nil || rateLimitTable != 1 || textDays != 30 || metadataDays != 90 {
		t.Fatalf("legacy receipt changed: text=%q key=%v hash=%v attempts=%d", text, idempotencyKey, payloadHash, attempts)
	}
	if _, err := pool.Exec(ctx, `UPDATE notification_outbox SET status='processing' WHERE id=$1`, receiptID); err != nil {
		t.Fatal("upgraded status constraint:", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE notification_outbox SET status='delivered',text=NULL WHERE id=$1`, receiptID); err != nil {
		t.Fatal("upgraded text retention constraint:", err)
	}
}

func TestRegistryStoreRejectsStaleChangesAndDuplicates(t *testing.T) {
	store, pool := isolatedStore(t)
	ctx := context.Background()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	identity := registry.BotIdentity{TelegramID: time.Now().UnixNano(), Username: "bot"}
	bot, err := store.CreateBot(ctx, identity, []byte("encrypted-token"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateBot(ctx, identity, []byte("other")); !errors.Is(err, registry.ErrDuplicate) {
		t.Fatalf("duplicate bot accepted: %v", err)
	}
	if _, err := store.GetBot(ctx, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, registry.ErrNotFound) {
		t.Fatalf("missing bot: %v", err)
	}
	if _, err := store.ActiveBot(ctx, bot.ID); err != nil {
		t.Fatalf("active bot unavailable: %v", err)
	}
	if _, err := store.ActiveBot(ctx, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, registry.ErrNotFound) {
		t.Fatalf("missing active bot: %v", err)
	}
	chat := registry.ChatIdentity{ChatID: "-100123", Type: "channel"}
	destination, err := store.CreateDestination(ctx, bot.ID, bot.Version, chat)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateDestination(ctx, bot.ID, bot.Version, chat); !errors.Is(err, registry.ErrDuplicate) {
		t.Fatalf("duplicate destination accepted: %v", err)
	}
	if _, err := store.CreateDestination(ctx, bot.ID, bot.Version+1, registry.ChatIdentity{ChatID: "-100124", Type: "channel"}); !errors.Is(err, registry.ErrChanged) {
		t.Fatalf("stale destination accepted: %v", err)
	}
	if _, err := store.ActivateDestination(ctx, destination.ID, destination.Version, bot.Version+1, chat); !errors.Is(err, registry.ErrChanged) {
		t.Fatalf("stale revalidation accepted: %v", err)
	}
	if _, err := store.ActivateRotation(ctx, bot.ID, bot.Version+1, identity, []byte("new")); !errors.Is(err, registry.ErrChanged) {
		t.Fatalf("stale rotation accepted: %v", err)
	}
	if _, err := store.DisableDestination(ctx, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, registry.ErrNotFound) {
		t.Fatalf("missing destination: %v", err)
	}
	if _, err := store.GetDestination(ctx, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, registry.ErrNotFound) {
		t.Fatalf("missing destination read: %v", err)
	}
	if _, err := store.BeginRotation(ctx, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, registry.ErrNotFound) {
		t.Fatalf("missing bot rotation: %v", err)
	}
	if _, err := store.DisableBot(ctx, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, registry.ErrNotFound) {
		t.Fatalf("missing bot disable: %v", err)
	}
	if _, err := store.DisableBot(ctx, bot.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ActiveBot(ctx, bot.ID); !errors.Is(err, registry.ErrInactive) {
		t.Fatalf("disabled bot active: %v", err)
	}
	if _, err := pool.Exec(ctx, `DROP TABLE telegram_destinations CASCADE`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.BeginRotation(ctx, bot.ID); err == nil {
		t.Fatal("rotation committed after dependent table failed")
	}
	if _, err := store.DisableBot(ctx, bot.ID); err == nil {
		t.Fatal("disable committed after dependent table failed")
	}
	pool.Close()
	if _, err := store.BeginRotation(ctx, bot.ID); err == nil {
		t.Fatal("closed database accepted rotation")
	}
	if _, err := store.DisableBot(ctx, bot.ID); err == nil {
		t.Fatal("closed database accepted disable")
	}
}

func TestDestinationCreationWaitsForBotDisable(t *testing.T) {
	store, pool := isolatedStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	bot, err := store.CreateBot(ctx, registry.BotIdentity{TelegramID: time.Now().UnixNano(), Username: "bot"}, []byte("encrypted-token"))
	if err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `UPDATE telegram_bots SET status = 'disabled', version = version + 1 WHERE id = $1`, bot.ID); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		close(started)
		_, err := store.CreateDestination(ctx, bot.ID, bot.Version, registry.ChatIdentity{ChatID: "-100123", Type: "channel"})
		result <- err
	}()
	<-started
	select {
	case err := <-result:
		t.Fatalf("destination creation bypassed in-progress disable: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if !errors.Is(err, registry.ErrChanged) {
			t.Fatalf("destination survived bot disable: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("destination creation did not resume after disable")
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM telegram_destinations WHERE bot_id = $1 AND status = 'active'`, bot.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("disabled bot has active destination: count=%d error=%v", count, err)
	}
}
