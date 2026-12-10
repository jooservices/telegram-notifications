//go:build integration

package summary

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

func isolated(t *testing.T) *pgxpool.Pool {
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
	schema := fmt.Sprintf("jootn_summary_%d", time.Now().UnixNano())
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
	return pool
}

func TestEmptyDashboard(t *testing.T) {
	d, err := New(isolated(t), 10).Dashboard(context.Background())
	if err != nil || d.Producers.Total != 0 || len(d.Deliveries) != 24 || len(d.Attention) != 0 || d.Queue.Max != 10 {
		t.Fatalf("empty dashboard: %+v %v", d, err)
	}
}

func TestDashboardFailuresOnEveryQuery(t *testing.T) {
	ctx := context.Background()
	for _, table := range []string{"notification_producers", "telegram_bots", "telegram_destinations", "notification_outbox"} {
		pool := isolated(t)
		if _, err := pool.Exec(ctx, "DROP TABLE "+table+" CASCADE"); err != nil {
			t.Fatal(err)
		}
		if _, err := New(pool, 10).Dashboard(ctx); err == nil {
			t.Fatalf("dashboard accepted a missing %s", table)
		}
	}
	for name, statements := range map[string][]string{
		"attention destinations": {`DROP TABLE producer_rate_state CASCADE`, `ALTER TABLE telegram_destinations RENAME COLUMN label TO caption`},
		"attention quota":        {`DROP TABLE producer_rate_state CASCADE`},
		"hours scan":             {`ALTER TABLE notification_outbox RENAME COLUMN completed_at TO finished_at`},
	} {
		pool := isolated(t)
		for _, s := range statements {
			if _, err := pool.Exec(ctx, s); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}
		if _, err := New(pool, 10).Dashboard(ctx); err == nil {
			t.Fatalf("%s: broken schema accepted", name)
		}
	}
}

func TestAttentionListsDisabledChannelsAndHighQuota(t *testing.T) {
	ctx := context.Background()
	pool := isolated(t)
	var botID, producerID string
	if err := pool.QueryRow(ctx, `INSERT INTO telegram_bots(telegram_id,username,token_ciphertext,status) VALUES(1,'b','\x00','active') RETURNING id::text`).Scan(&botID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO telegram_destinations(bot_id,chat_id,chat_type,status) VALUES($1,'-1','channel','disabled')`, botID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO notification_producers(name,status) VALUES('p','active') RETURNING id::text`).Scan(&producerID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO producer_rate_state(producer_id,tokens,refilled_at,usage_day,usage_count) VALUES($1,1,now(),(now() AT TIME ZONE 'utc')::date,9500)`, producerID); err != nil {
		t.Fatal(err)
	}
	d, err := New(pool, 10).Dashboard(ctx)
	if err != nil || len(d.Attention) != 2 || d.Attention[0].Kind != "destination_disabled" || d.Attention[0].Subject != "-1" || d.Attention[1].Kind != "quota_high" || d.Attention[1].Detail != "Used 9500 of 10000 today" {
		t.Fatalf("attention: %+v %v", d, err)
	}
}

func TestQueueCountsTheSameWorkAsTheCapacityLimit(t *testing.T) {
	ctx := context.Background()
	pool := isolated(t)
	var botID, destinationID, producerID string
	if err := pool.QueryRow(ctx, `INSERT INTO telegram_bots(telegram_id,username,token_ciphertext,status) VALUES(1,'b','\x00','active') RETURNING id::text`).Scan(&botID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO telegram_destinations(bot_id,chat_id,chat_type,status) VALUES($1,'-1','channel','active') RETURNING id::text`, botID).Scan(&destinationID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO notification_producers(name,status) VALUES('p','active') RETURNING id::text`).Scan(&producerID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO notification_outbox(producer_id,destination_id,status,text,completed_at) VALUES
		($1,$2,'accepted','hello',NULL),
		($1,$2,'processing','hello',NULL),
		($1,$2,'uncertain',NULL,NULL),
		($1,$2,'uncertain',NULL,now()),
		($1,$2,'delivered',NULL,now())`, producerID, destinationID); err != nil {
		t.Fatal(err)
	}
	d, err := New(pool, 10).Dashboard(ctx)
	if err != nil || d.Queue.Pending != 3 {
		t.Fatalf("pending=%d err=%v, want accepted, processing and the uncertain send still awaiting a decision", d.Queue.Pending, err)
	}
}
