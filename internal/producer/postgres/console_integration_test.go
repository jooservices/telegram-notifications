//go:build integration

package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/jooservices/telegram-notifications/internal/producer"
)

const missingID = "00000000-0000-0000-0000-000000000000"

func TestKeyLifecycleAndAuthentication(t *testing.T) {
	store, pool, identity, destination, _ := fixture(t)
	ctx := context.Background()
	second, err := store.IssueKey(ctx, identity.ID, [32]byte{5}, "operator:test")
	if err != nil || second.Status != "active" || second.LastUsedAt != nil {
		t.Fatalf("issue: %+v %v", second, err)
	}
	if _, err := store.IssueKey(ctx, identity.ID, [32]byte{5}, "operator:test"); !errors.Is(err, producer.ErrDuplicate) {
		t.Fatalf("duplicate key hash: %v", err)
	}
	if _, err := store.IssueKey(ctx, missingID, [32]byte{6}, "operator:test"); !errors.Is(err, producer.ErrNotFound) {
		t.Fatalf("unknown producer: %v", err)
	}
	keys, err := store.ListKeys(ctx, identity.ID)
	if err != nil || len(keys) != 2 {
		t.Fatalf("list: %v %v", keys, err)
	}
	if _, err := store.ListKeys(ctx, missingID); !errors.Is(err, producer.ErrNotFound) {
		t.Fatalf("list unknown: %v", err)
	}
	request := testSubmission(destination.ID)
	request.KeyHash = [32]byte{5}
	request.IdempotencyKey = "second-key-1"
	if _, err := store.Submit(ctx, request); err != nil {
		t.Fatalf("second key submit: %v", err)
	}
	var used bool
	if err := pool.QueryRow(ctx, `SELECT last_used_at IS NOT NULL FROM producer_keys WHERE id=$1`, second.ID).Scan(&used); err != nil || !used {
		t.Fatalf("key use not recorded: %v %v", used, err)
	}
	revoked, err := store.RevokeKey(ctx, identity.ID, second.ID, "operator:test")
	if err != nil || revoked.Status != "revoked" || revoked.RevokedAt == nil {
		t.Fatalf("revoke: %+v %v", revoked, err)
	}
	again, err := store.RevokeKey(ctx, identity.ID, second.ID, "operator:test")
	if err != nil || again.Status != "revoked" {
		t.Fatalf("repeat revoke: %+v %v", again, err)
	}
	var audits int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM notification_audit WHERE target_type='producer_key' AND target_id=$1`, second.ID).Scan(&audits)
	if audits != 2 {
		t.Fatalf("issue and one revoke must be audited, got %d", audits)
	}
	request.IdempotencyKey = "second-key-2"
	if _, err := store.Submit(ctx, request); !errors.Is(err, producer.ErrUnauthenticated) {
		t.Fatalf("revoked key accepted: %v", err)
	}
	if _, err := store.Receipt(ctx, [32]byte{5}, missingID); !errors.Is(err, producer.ErrUnauthenticated) {
		t.Fatalf("revoked key read a receipt: %v", err)
	}
	if _, err := store.RevokeKey(ctx, identity.ID, missingID, "operator:test"); !errors.Is(err, producer.ErrNotFound) {
		t.Fatalf("unknown key: %v", err)
	}
	if _, err := store.DisableProducer(ctx, identity.ID, "operator:test"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.IssueKey(ctx, identity.ID, [32]byte{7}, "operator:test"); !errors.Is(err, producer.ErrInactive) {
		t.Fatalf("key for disabled producer: %v", err)
	}
}

func TestKeyStoreFailures(t *testing.T) {
	store, pool, identity, _, _ := fixture(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `DROP TABLE notification_audit`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.IssueKey(ctx, identity.ID, [32]byte{8}, "actor"); err == nil {
		t.Fatal("key issued without audit")
	}
	if _, err := store.CreateProducer(ctx, "another", [32]byte{9}, "actor"); err == nil {
		t.Fatal("producer created without audit")
	}
	pool.Close()
	for name, run := range map[string]func() error{
		"issue":  func() error { _, err := store.IssueKey(ctx, identity.ID, [32]byte{8}, "a"); return err },
		"list":   func() error { _, err := store.ListKeys(ctx, identity.ID); return err },
		"revoke": func() error { _, err := store.RevokeKey(ctx, identity.ID, missingID, "a"); return err },
	} {
		if err := run(); err == nil {
			t.Fatalf("%s accepted a closed pool", name)
		}
	}
}

func TestKeyQueryAndAuditFailuresOnBrokenTables(t *testing.T) {
	store, pool, identity, _, _ := fixture(t)
	ctx := context.Background()
	key, err := store.IssueKey(ctx, identity.ID, [32]byte{4}, "a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE producer_keys RENAME COLUMN created_at TO created_when`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ListKeys(ctx, identity.ID); err == nil {
		t.Fatal("list accepted a broken table")
	}
	if _, err := store.RevokeKey(ctx, identity.ID, key.ID, "a"); err == nil {
		t.Fatal("revoke accepted a broken table")
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE producer_keys RENAME COLUMN created_when TO created_at`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DROP TABLE notification_audit`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RevokeKey(ctx, identity.ID, key.ID, "a"); err == nil {
		t.Fatal("revoke committed without audit")
	}
}

func TestLimitsStoreReadsWritesAndFailures(t *testing.T) {
	store, pool, identity, destination, _ := fixture(t)
	ctx := context.Background()
	defaults, err := store.Defaults(ctx)
	if err != nil || defaults.RatePerMinute != 60 || defaults.Burst != 20 || defaults.DailyQuota == nil || *defaults.DailyQuota != 10000 {
		t.Fatalf("defaults: %+v %v", defaults, err)
	}
	quota := 7
	updated, err := store.SetDefaults(ctx, producer.Limits{RatePerMinute: 30, Burst: 3, DailyQuota: &quota}, "a")
	if err != nil || updated.Burst != 3 {
		t.Fatalf("set defaults: %+v %v", updated, err)
	}
	read, err := store.ProducerLimits(ctx, identity.ID)
	if err != nil || read.Custom || read.RatePerMinute != 30 || read.DailyQuota == nil || *read.DailyQuota != 7 || read.UsedToday != 0 {
		t.Fatalf("effective limits follow defaults: %+v %v", read, err)
	}
	custom, err := store.SetProducerLimits(ctx, identity.ID, producer.Limits{RatePerMinute: 0, Burst: 1}, "a")
	if err != nil || !custom.Custom || custom.DailyQuota != nil {
		t.Fatalf("custom: %+v %v", custom, err)
	}
	if _, err := store.SetProducerLimits(ctx, identity.ID, producer.Limits{RatePerMinute: 5, Burst: 2}, "a"); err != nil {
		t.Fatalf("second write must update: %v", err)
	}
	all, err := store.ListProducerLimits(ctx)
	if err != nil || len(all) != 1 || all[0].RatePerMinute != 5 {
		t.Fatalf("list: %+v %v", all, err)
	}
	if _, err := store.ProducerLimits(ctx, missingID); !errors.Is(err, producer.ErrNotFound) {
		t.Fatalf("unknown producer limits: %v", err)
	}
	if _, err := store.SetProducerLimits(ctx, missingID, producer.Limits{RatePerMinute: 1, Burst: 1}, "a"); !errors.Is(err, producer.ErrNotFound) {
		t.Fatalf("limits for unknown producer: %v", err)
	}
	if _, err := store.SetProducerLimits(ctx, identity.ID, producer.Limits{RatePerMinute: -1, Burst: 1}, "a"); err == nil {
		t.Fatal("database accepted a negative rate")
	}
	if _, err := pool.Exec(ctx, `DROP TABLE notification_audit`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetProducerLimits(ctx, identity.ID, producer.Limits{RatePerMinute: 1, Burst: 1}, "a"); err == nil {
		t.Fatal("limits committed without audit")
	}
	if _, err := store.SetDefaults(ctx, producer.Limits{RatePerMinute: 1, Burst: 1}, "a"); err == nil {
		t.Fatal("defaults committed without audit")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM producer_limit_defaults`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Submit(ctx, testSubmission(destination.ID)); !errors.Is(err, producer.ErrNotFound) {
		t.Fatalf("submit without a defaults row: %v", err)
	}
	if _, err := pool.Exec(ctx, `DROP TABLE producer_limit_defaults CASCADE`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Defaults(ctx); err == nil {
		t.Fatal("defaults read from a missing table")
	}
	if _, err := store.ListProducerLimits(ctx); err == nil {
		t.Fatal("list accepted a missing table")
	}
	if _, err := store.SetDefaults(ctx, producer.Limits{RatePerMinute: 1, Burst: 1}, "a"); err == nil {
		t.Fatal("defaults write accepted a missing table")
	}
	if _, err := store.SetProducerLimits(ctx, identity.ID, producer.Limits{RatePerMinute: 1, Burst: 1}, "a"); err == nil {
		t.Fatal("limits write accepted a missing table")
	}
	if _, err := store.Submit(ctx, testSubmission(destination.ID)); err == nil {
		t.Fatal("submit accepted missing limit tables")
	}
	pool.Close()
	if _, err := store.ProducerLimits(ctx, identity.ID); err == nil {
		t.Fatal("closed pool read")
	}
	if _, err := store.ListProducerLimits(ctx); err == nil {
		t.Fatal("closed pool list")
	}
	if _, err := store.SetDefaults(ctx, producer.Limits{RatePerMinute: 1, Burst: 1}, "a"); err == nil {
		t.Fatal("closed pool defaults write")
	}
	if _, err := store.SetProducerLimits(ctx, identity.ID, producer.Limits{RatePerMinute: 1, Burst: 1}, "a"); err == nil {
		t.Fatal("closed pool limits write")
	}
}

func TestAllowanceFailuresDoNotAcceptWork(t *testing.T) {
	store, pool, _, destination, _ := fixture(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `DROP TABLE producer_rate_state`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Submit(ctx, testSubmission(destination.ID)); err == nil {
		t.Fatal("submit accepted without counter table")
	}
	var queued int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM notification_outbox`).Scan(&queued)
	if queued != 0 {
		t.Fatalf("work queued despite the failure: %d", queued)
	}
	if _, err := pool.Exec(ctx, `CREATE TABLE producer_rate_state (producer_id uuid PRIMARY KEY, tokens double precision NOT NULL DEFAULT 0, refilled_at timestamptz NOT NULL DEFAULT now(), usage_day date NOT NULL DEFAULT current_date, usage_count integer NOT NULL DEFAULT 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE producer_rate_state RENAME COLUMN usage_count TO usage_total`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Submit(ctx, testSubmission(destination.ID)); err == nil {
		t.Fatal("submit accepted with a broken counter table")
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE producer_rate_state RENAME COLUMN usage_total TO usage_count`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE producer_rate_state ADD CONSTRAINT never_spend CHECK (tokens < 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Submit(ctx, testSubmission(destination.ID)); err == nil {
		t.Fatal("submit accepted although the counter could not be stored")
	}
}

func TestListViewsAndAuditFilter(t *testing.T) {
	store, pool, identity, destination, grant := fixture(t)
	ctx := context.Background()
	producers, err := store.ListProducers(ctx)
	if err != nil || len(producers) != 1 || producers[0].ActiveKeys != 1 || producers[0].TextDays != 30 || producers[0].MetadataDays != 90 {
		t.Fatalf("producers: %+v %v", producers, err)
	}
	grants, err := store.ListGrants(ctx)
	if err != nil || len(grants) != 1 || grants[0].ID != grant.ID || grants[0].ProducerName != "speedtest" || grants[0].ChatID != destination.ChatID || grants[0].BotUsername != "bot" {
		t.Fatalf("grants: %+v %v", grants, err)
	}
	all, err := store.AuditByAction(ctx, 100, "")
	if err != nil || len(all) < 3 {
		t.Fatalf("audit: %v %v", all, err)
	}
	granted, err := store.AuditByAction(ctx, 100, "granted")
	if err != nil || len(granted) != 1 || granted[0].Action != "granted" {
		t.Fatalf("filtered: %v %v", granted, err)
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE notification_grants RENAME COLUMN status TO state`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ListGrants(ctx); err == nil {
		t.Fatal("grants accepted a broken table")
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE notification_producers RENAME COLUMN name TO label`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ListProducers(ctx); err == nil {
		t.Fatal("producers accepted a broken table")
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE notification_audit RENAME COLUMN actor TO who`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AuditByAction(ctx, 10, ""); err == nil {
		t.Fatal("audit accepted a broken table")
	}
	_ = identity
	pool.Close()
	if _, err := store.ListProducers(ctx); err == nil {
		t.Fatal("closed pool producers")
	}
	if _, err := store.ListGrants(ctx); err == nil {
		t.Fatal("closed pool grants")
	}
}

func TestCounterReadFailureAndScanFailures(t *testing.T) {
	store, pool, identity, destination, _ := fixture(t)
	ctx := context.Background()
	if _, err := store.IssueKey(ctx, identity.ID, [32]byte{3}, "a"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE producer_keys ALTER COLUMN created_at TYPE text USING created_at::text`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ListKeys(ctx, identity.ID); err == nil {
		t.Fatal("key rows with an unreadable column were accepted")
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE notification_producers ALTER COLUMN created_at TYPE text USING created_at::text`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ListProducers(ctx); err == nil {
		t.Fatal("producer rows with an unreadable column were accepted")
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE telegram_destinations ALTER COLUMN chat_id TYPE boolean USING true`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ListGrants(ctx); err == nil {
		t.Fatal("grant rows with an unreadable column were accepted")
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE notification_producers ALTER COLUMN name TYPE boolean USING true`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ListProducerLimits(ctx); err == nil {
		t.Fatal("limit rows with an unreadable column were accepted")
	}
	if _, err := store.SetProducerLimits(ctx, identity.ID, producer.Limits{RatePerMinute: 1, Burst: 1}, "a"); err == nil {
		t.Fatal("limits were returned from an unreadable row")
	}
	// The counter row can be inserted but not read back into the expected types.
	if _, err := pool.Exec(ctx, `ALTER TABLE producer_rate_state DROP CONSTRAINT producer_rate_state_usage_count_check`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE producer_rate_state ALTER COLUMN usage_count DROP DEFAULT, ALTER COLUMN usage_count TYPE text USING usage_count::text`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Submit(ctx, testSubmission(destination.ID)); err == nil {
		t.Fatal("submit accepted although the counter row could not be read")
	}
}

func TestCreateProducerFailsWithoutKeyTable(t *testing.T) {
	store, pool, _, _, _ := fixture(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `DROP TABLE producer_keys CASCADE`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateProducer(ctx, "keyless", [32]byte{9}, "a"); err == nil {
		t.Fatal("producer created without its first key")
	}
	var count int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM notification_producers WHERE name='keyless'`).Scan(&count)
	if count != 0 {
		t.Fatal("producer persisted without its first key")
	}
}

func TestRevokingACarriedOverKeyClearsTheLegacyColumn(t *testing.T) {
	store, pool, identity, _, _ := fixture(t)
	ctx := context.Background()
	legacy, err := store.ListKeys(ctx, identity.ID)
	if err != nil || len(legacy) != 1 {
		t.Fatalf("fixture key: %v %v", legacy, err)
	}
	other, err := store.IssueKey(ctx, identity.ID, [32]byte{6}, "a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE notification_producers SET key_hash=$2 WHERE id=$1`, identity.ID, []byte{1, 1, 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE producer_keys SET key_hash=$2 WHERE id=$1`, legacy[0].ID, []byte{1, 1, 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RevokeKey(ctx, identity.ID, other.ID, "a"); err != nil {
		t.Fatal(err)
	}
	var column []byte
	if err := pool.QueryRow(ctx, `SELECT key_hash FROM notification_producers WHERE id=$1`, identity.ID).Scan(&column); err != nil || len(column) == 0 {
		t.Fatalf("revoking a different key must leave the legacy column alone: %v %v", column, err)
	}
	if _, err := store.RevokeKey(ctx, identity.ID, legacy[0].ID, "a"); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT key_hash FROM notification_producers WHERE id=$1`, identity.ID).Scan(&column); err != nil || column != nil {
		t.Fatalf("revoked legacy key stays valid for the previous release: %v %v", column, err)
	}
}

func TestRevokeIsAtomicWithClearingTheLegacyColumn(t *testing.T) {
	store, pool, identity, _, _ := fixture(t)
	ctx := context.Background()
	key, err := store.IssueKey(ctx, identity.ID, [32]byte{9}, "a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE notification_producers DROP COLUMN key_hash`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RevokeKey(ctx, identity.ID, key.ID, "a"); err == nil {
		t.Fatal("revoke succeeded although the legacy column could not be cleared")
	}
	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM producer_keys WHERE id=$1`, key.ID).Scan(&status); err != nil || status != "active" {
		t.Fatalf("a failed revoke must leave the key active: %q %v", status, err)
	}
}

func TestUsageDayStoredWithTheCountItWasJudgedAgainst(t *testing.T) {
	store, pool, _, destination, _ := fixture(t)
	ctx := context.Background()
	if _, err := store.Submit(ctx, testSubmission(destination.ID)); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE producer_rate_state SET usage_day=(clock_timestamp() AT TIME ZONE 'utc')::date-1, usage_count=9999`); err != nil {
		t.Fatal(err)
	}
	request := testSubmission(destination.ID)
	request.IdempotencyKey = "next-day-1"
	if _, err := store.Submit(ctx, request); err != nil {
		t.Fatalf("a new day must start from zero: %v", err)
	}
	var count int
	var current bool
	if err := pool.QueryRow(ctx, `SELECT usage_count, usage_day=(clock_timestamp() AT TIME ZONE 'utc')::date FROM producer_rate_state`).Scan(&count, &current); err != nil || count != 1 || !current {
		t.Fatalf("stored count=%d current day=%v err=%v", count, current, err)
	}
}
