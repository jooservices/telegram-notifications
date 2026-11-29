//go:build integration

package retention

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	registrydb "github.com/jooservices/telegram-notifications/internal/registry/postgres"
)

func fixture(t *testing.T) (*Store, *pgxpool.Pool) {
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
	schema := pgx.Identifier{fmt.Sprintf("jootn_retention_%d", time.Now().UnixNano())}.Sanitize()
	if _, err := admin.Exec(context.Background(), "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	settings, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	settings.ConnConfig.RuntimeParams["search_path"] = schema[1 : len(schema)-1]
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

func seed(t *testing.T, pool *pgxpool.Pool, ageDays int, status string, textDays, metadataDays int) string {
	t.Helper()
	ctx := context.Background()
	var botID, destinationID, producerID, id string
	if err := pool.QueryRow(ctx, `INSERT INTO telegram_bots(telegram_id,username,token_ciphertext,status)
		VALUES($1,'retention_bot','\x01','active') RETURNING id::text`, time.Now().UnixNano()).Scan(&botID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO telegram_destinations(bot_id,chat_id,chat_type,status)
		VALUES($1,$2,'private','active') RETURNING id::text`, botID, botID).Scan(&destinationID); err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("p_%d", time.Now().UnixNano())
	if err := pool.QueryRow(ctx, `INSERT INTO notification_producers(name,key_hash,status,text_retention_days,metadata_retention_days)
		VALUES($1,$2,'active',$3,$4) RETURNING id::text`, name, []byte(name), textDays, metadataDays).Scan(&producerID); err != nil {
		t.Fatal(err)
	}
	if status == "accepted" {
		if err := pool.QueryRow(ctx, `INSERT INTO notification_outbox(producer_id,destination_id,text,status,accepted_at)
			VALUES($1,$2,'private text','accepted',now()-make_interval(days=>$3)) RETURNING id::text`, producerID, destinationID, ageDays).Scan(&id); err != nil {
			t.Fatal(err)
		}
	} else {
		if err := pool.QueryRow(ctx, `INSERT INTO notification_outbox(producer_id,destination_id,text,status,accepted_at,completed_at)
			VALUES($1,$2,'private text',$3,now()-make_interval(days=>$4),now()-make_interval(days=>$4)) RETURNING id::text`, producerID, destinationID, status, ageDays).Scan(&id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO notification_audit(actor,target_type,target_id,action,occurred_at)
		VALUES('worker','notification',$1,$2,now()-make_interval(days=>$3))`, id, status, ageDays); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestRetentionUsesTerminalTimeAndProducerPolicy_AC3(t *testing.T) {
	store, pool := fixture(t)
	keep := seed(t, pool, 29, "delivered", 30, 90)
	redact := seed(t, pool, 31, "failed", 30, 90)
	remove := seed(t, pool, 91, "uncertain", 30, 90)
	sensitiveRedact := seed(t, pool, 8, "delivered", 7, 30)
	sensitiveRemove := seed(t, pool, 31, "failed", 7, 30)
	pending := seed(t, pool, 100, "accepted", 7, 30)
	counts, err := store.Run(context.Background())
	if err != nil || counts.TextPurged != 4 || counts.MetadataPurged != 2 || counts.AuditPurged != 3 {
		t.Fatalf("retention counts: %+v %v", counts, err)
	}
	for _, tc := range []struct {
		id              string
		exists, hasText bool
	}{
		{keep, true, true}, {redact, true, false}, {remove, false, false},
		{sensitiveRedact, true, false}, {sensitiveRemove, false, false}, {pending, true, true},
	} {
		var text *string
		err := pool.QueryRow(context.Background(), `SELECT text FROM notification_outbox WHERE id=$1`, tc.id).Scan(&text)
		if tc.exists && (err != nil || (text != nil) != tc.hasText) {
			t.Fatalf("unexpected retained text for %s: text=%v err=%v", tc.id, text, err)
		}
		if !tc.exists && err != pgx.ErrNoRows {
			t.Fatalf("expired metadata still present for %s: %v", tc.id, err)
		}
	}
	if second, err := store.Run(context.Background()); err != nil || second != (Counts{}) {
		t.Fatalf("cleanup was not idempotent: %+v %v", second, err)
	}
}

func TestRetentionRollbackAndClosedPool(t *testing.T) {
	for _, tc := range []struct{ name, table, action string }{
		{"text update", "notification_outbox", "UPDATE"},
		{"audit delete", "notification_audit", "DELETE"},
		{"metadata delete", "notification_outbox", "DELETE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, pool := fixture(t)
			id := seed(t, pool, 91, "delivered", 30, 90)
			if _, err := pool.Exec(context.Background(), `CREATE FUNCTION reject_retention() RETURNS trigger LANGUAGE plpgsql AS $$
				BEGIN RAISE EXCEPTION 'injected cleanup failure'; END $$`); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(context.Background(), `CREATE TRIGGER reject_retention BEFORE `+tc.action+` ON `+tc.table+
				` FOR EACH ROW EXECUTE FUNCTION reject_retention()`); err != nil {
				t.Fatal(err)
			}
			if _, err := store.Run(context.Background()); err == nil {
				t.Fatal("failed cleanup committed")
			}
			var text string
			if err := pool.QueryRow(context.Background(), `SELECT text FROM notification_outbox WHERE id=$1`, id).Scan(&text); err != nil || text != "private text" {
				t.Fatalf("failed cleanup did not roll back: %q %v", text, err)
			}
		})
	}
	store, pool := fixture(t)
	pool.Close()
	if _, err := store.Run(context.Background()); err == nil {
		t.Fatal("closed pool accepted cleanup")
	}
}
