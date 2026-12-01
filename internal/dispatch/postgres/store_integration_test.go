//go:build integration

package postgres

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jooservices/telegram-notifications/internal/dispatch"
	"github.com/jooservices/telegram-notifications/internal/dispatch/telegram"
	"github.com/jooservices/telegram-notifications/internal/registry"
	registrydb "github.com/jooservices/telegram-notifications/internal/registry/postgres"
)

func fixture(t *testing.T) (*Store, *pgxpool.Pool, string) {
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
	schema := fmt.Sprintf("jootn_dispatch_%d", time.Now().UnixNano())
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
	var botID, destinationID, producerID, receiptID string
	ctx := context.Background()
	if err := pool.QueryRow(ctx, `INSERT INTO telegram_bots(telegram_id,username,token_ciphertext,status)
		VALUES(12345,'test_bot','\x01','active') RETURNING id::text`).Scan(&botID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO telegram_destinations(bot_id,chat_id,chat_type,status)
		VALUES($1,'-100123','channel','active') RETURNING id::text`, botID).Scan(&destinationID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO notification_producers(name,key_hash,status)
		VALUES('test_producer','\x01','active') RETURNING id::text`).Scan(&producerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO notification_outbox(producer_id,destination_id,text)
		VALUES($1,$2,'hello') RETURNING id::text`, producerID, destinationID).Scan(&receiptID); err != nil {
		t.Fatal(err)
	}
	return New(pool), pool, receiptID
}

func TestClaimRecoversUnsentWorkAfterRestart_AC1(t *testing.T) {
	store, pool, id := fixture(t)
	ctx := context.Background()
	first, err := store.Claim(ctx, 1, 30*time.Second)
	if err != nil || len(first) != 1 || first[0].ID != id || first[0].Attempt != 1 || first[0].ChatID != "-100123" || len(first[0].BotSecret) == 0 {
		t.Fatalf("first claim: %+v %v", first, err)
	}
	if claims, err := store.Claim(ctx, 1, 30*time.Second); err != nil || len(claims) != 0 {
		t.Fatalf("live claim was stolen: %+v %v", claims, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE notification_outbox SET lease_until=now()-interval '1 second' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	restarted := New(pool)
	second, err := restarted.Claim(ctx, 1, 30*time.Second)
	if err != nil || len(second) != 1 || second[0].ID != id || second[0].Token == first[0].Token || second[0].Attempt != 2 {
		t.Fatalf("expired unsent claim not recovered: %+v %v", second, err)
	}
	if err := restarted.MarkDispatchStarted(ctx, second[0]); err != nil {
		t.Fatal(err)
	}
	if err := restarted.Complete(ctx, second[0], "delivered", 42); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM notification_outbox WHERE id=$1`, id).Scan(&status); err != nil || status != "delivered" {
		t.Fatalf("receipt not durable: %s %v", status, err)
	}
}

func TestTwoWorkersCannotOwnSameClaim_AC2(t *testing.T) {
	store, pool, id := fixture(t)
	var group sync.WaitGroup
	results := make(chan []dispatch.Claim, 2)
	errorsOut := make(chan error, 2)
	for range 2 {
		group.Add(1)
		go func() {
			defer group.Done()
			claims, err := store.Claim(context.Background(), 1, 30*time.Second)
			results <- claims
			errorsOut <- err
		}()
	}
	group.Wait()
	close(results)
	close(errorsOut)
	for err := range errorsOut {
		if err != nil {
			t.Fatal(err)
		}
	}
	count := 0
	for claims := range results {
		count += len(claims)
	}
	if count != 1 {
		t.Fatalf("workers obtained %d claims", count)
	}
	var attempts int
	if err := pool.QueryRow(context.Background(), `SELECT attempt_count FROM notification_outbox WHERE id=$1`, id).Scan(&attempts); err != nil || attempts != 1 {
		t.Fatalf("attempts=%d error=%v", attempts, err)
	}
}

func TestStaleClaimCannotOverwriteNewerState_AC3(t *testing.T) {
	store, pool, id := fixture(t)
	ctx := context.Background()
	first, err := store.Claim(ctx, 1, 30*time.Second)
	if err != nil || len(first) != 1 {
		t.Fatalf("first claim: %+v %v", first, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE notification_outbox SET lease_until=now()-interval '1 second' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	second, err := store.Claim(ctx, 1, 30*time.Second)
	if err != nil || len(second) != 1 {
		t.Fatalf("second claim: %+v %v", second, err)
	}
	if err := store.MarkDispatchStarted(ctx, first[0]); !errors.Is(err, dispatch.ErrStaleClaim) {
		t.Fatalf("stale start accepted: %v", err)
	}
	if err := store.Complete(ctx, first[0], "delivered", 42); !errors.Is(err, dispatch.ErrStaleClaim) {
		t.Fatalf("stale completion accepted: %v", err)
	}
	if err := store.MarkDispatchStarted(ctx, second[0]); err != nil {
		t.Fatal(err)
	}
	if err := store.Complete(ctx, second[0], "delivered", 42); err != nil {
		t.Fatal(err)
	}
	if err := store.Complete(ctx, second[0], "failed", 0); !errors.Is(err, dispatch.ErrStaleClaim) {
		t.Fatalf("terminal result overwritten: %v", err)
	}
	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM notification_outbox WHERE id=$1`, id).Scan(&status); err != nil || status != "delivered" {
		t.Fatalf("newer result lost: %s %v", status, err)
	}
}

func TestExpiredDispatchedClaimBecomesUncertain(t *testing.T) {
	store, pool, id := fixture(t)
	ctx := context.Background()
	first, err := store.Claim(ctx, 1, 30*time.Second)
	if err != nil || len(first) != 1 {
		t.Fatalf("first claim: %+v %v", first, err)
	}
	if err := store.MarkDispatchStarted(ctx, first[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE notification_outbox SET lease_until=now()-interval '1 second' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	claims, err := store.Claim(ctx, 1, time.Second)
	if err != nil || len(claims) != 0 {
		t.Fatalf("uncertain send reclaimed: %+v %v", claims, err)
	}
	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM notification_outbox WHERE id=$1`, id).Scan(&status); err != nil || status != "uncertain" {
		t.Fatalf("uncertain state missing: %s %v", status, err)
	}
	if err := store.Complete(ctx, first[0], "delivered", 42); !errors.Is(err, dispatch.ErrStaleClaim) {
		t.Fatalf("late result overwrote uncertain state: %v", err)
	}
}

func TestOneShotWorkerThroughRealOutboxAndMockTelegram(t *testing.T) {
	store, pool, id := fixture(t)
	box := registry.NewAESBox([32]byte{1})
	sealed, err := box.Seal("123:token")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(context.Background(), `UPDATE telegram_bots SET token_ciphertext=$1`, sealed); err != nil {
		t.Fatal(err)
	}
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if err := r.ParseForm(); err != nil || r.Form.Get("chat_id") != "-100123" || r.Form.Get("text") != "hello" {
			t.Errorf("bad send payload: %v %v", r.Form, err)
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":42}}`))
	}))
	defer server.Close()
	worker := dispatch.New(store, telegram.New(server.URL, box), 30*time.Second, 1, dispatch.Policy{MaxSendAttempts: 5})
	if count, err := worker.RunOnce(context.Background()); err != nil || count != 1 || requests != 1 {
		t.Fatalf("one-shot delivery: count=%d requests=%d error=%v", count, requests, err)
	}
	if count, err := worker.RunOnce(context.Background()); err != nil || count != 0 || requests != 1 {
		t.Fatalf("terminal work sent twice: count=%d requests=%d error=%v", count, requests, err)
	}
	var status string
	if err := pool.QueryRow(context.Background(), `SELECT status FROM notification_outbox WHERE id=$1`, id).Scan(&status); err != nil || status != "delivered" {
		t.Fatalf("delivery receipt: %s %v", status, err)
	}
}

func TestLostTelegramResponseDoesNotAutomaticallySendTwice(t *testing.T) {
	store, pool, id := fixture(t)
	box := registry.NewAESBox([32]byte{1})
	sealed, err := box.Seal("123:token")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(context.Background(), `UPDATE telegram_bots SET token_ciphertext=$1`, sealed); err != nil {
		t.Fatal(err)
	}
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		_, _ = w.Write([]byte("{")) // Telegram may have sent it, but its response was lost.
	}))
	defer server.Close()
	worker := dispatch.New(store, telegram.New(server.URL, box), 30*time.Second, 1, dispatch.Policy{MaxSendAttempts: 5})
	if count, err := worker.RunOnce(context.Background()); err != nil || count != 1 {
		t.Fatalf("unknown send: count=%d error=%v", count, err)
	}
	if count, err := worker.RunOnce(context.Background()); err != nil || count != 0 {
		t.Fatalf("uncertain send reclaimed: count=%d error=%v", count, err)
	}
	var status string
	if err := pool.QueryRow(context.Background(), `SELECT status FROM notification_outbox WHERE id=$1`, id).Scan(&status); err != nil || status != "uncertain" || requests != 1 {
		t.Fatalf("unknown result was duplicated or mislabeled: status=%s requests=%d error=%v", status, requests, err)
	}
}

func TestDefiniteFailureIsTerminalAndAudited(t *testing.T) {
	store, pool, id := fixture(t)
	ctx := context.Background()
	claims, err := store.Claim(ctx, 1, 30*time.Second)
	if err != nil || len(claims) != 1 {
		t.Fatalf("claim: %+v %v", claims, err)
	}
	if err := store.MarkDispatchStarted(ctx, claims[0]); err != nil {
		t.Fatal(err)
	}
	if err := store.Complete(ctx, claims[0], "failed", 0); err != nil {
		t.Fatal(err)
	}
	var status string
	var attempts int
	if err := pool.QueryRow(ctx, `SELECT status,attempt_count FROM notification_outbox WHERE id=$1`, id).Scan(&status, &attempts); err != nil {
		t.Fatal(err)
	}
	var auditCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM notification_audit WHERE target_id=$1 AND target_type='notification' AND action='failed'`, id).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if status != "failed" || attempts != 1 || auditCount != 1 {
		t.Fatalf("failure evidence: status=%s attempts=%d audit=%d", status, attempts, auditCount)
	}
}

func TestWorkerClassifiesUnreadableCredentialAsFailed(t *testing.T) {
	store, pool, id := fixture(t) // Fixture token is deliberately not valid AES-GCM ciphertext.
	worker := dispatch.New(store, telegram.New("http://127.0.0.1:1", registry.NewAESBox([32]byte{1})), 30*time.Second, 1, dispatch.Policy{MaxSendAttempts: 5})
	if count, err := worker.RunOnce(context.Background()); err != nil || count != 1 {
		t.Fatalf("credential failure: count=%d error=%v", count, err)
	}
	var status string
	if err := pool.QueryRow(context.Background(), `SELECT status FROM notification_outbox WHERE id=$1`, id).Scan(&status); err != nil || status != "failed" {
		t.Fatalf("credential failure mislabeled: %s %v", status, err)
	}
}

func TestClaimAndCompletionRejectInvalidBoundsAndClosedPool(t *testing.T) {
	store, pool, _ := fixture(t)
	ctx := context.Background()
	for _, input := range []struct {
		limit int
		lease time.Duration
	}{{0, time.Second}, {101, time.Second}, {1, 0}, {1, 6 * time.Minute}} {
		if _, err := store.Claim(ctx, input.limit, input.lease); err == nil {
			t.Fatal("invalid claim bounds accepted")
		}
	}
	if err := store.Complete(ctx, dispatch.Claim{}, "invalid", 0); err == nil {
		t.Fatal("invalid terminal state accepted")
	}
	pool.Close()
	if _, err := store.Claim(ctx, 1, time.Second); err == nil {
		t.Fatal("closed pool accepted claim")
	}
	if err := store.MarkDispatchStarted(ctx, dispatch.Claim{}); err == nil {
		t.Fatal("closed pool accepted dispatch start")
	}
	if err := store.Complete(ctx, dispatch.Claim{}, "failed", 0); err == nil {
		t.Fatal("closed pool accepted completion")
	}
}

func TestClaimRollsBackOnMissingTablesAndAuditFailure(t *testing.T) {
	t.Run("outbox missing", func(t *testing.T) {
		store, pool, _ := fixture(t)
		if _, err := pool.Exec(context.Background(), `DROP TABLE notification_outbox`); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Claim(context.Background(), 1, time.Second); err == nil {
			t.Fatal("claim accepted missing outbox")
		}
	})
	t.Run("claim update failure", func(t *testing.T) {
		store, pool, id := fixture(t)
		if _, err := pool.Exec(context.Background(), `CREATE FUNCTION fail_claim() RETURNS trigger LANGUAGE plpgsql AS $$
			BEGIN IF OLD.status='accepted' THEN RAISE EXCEPTION 'test claim failure'; END IF; RETURN NEW; END $$`); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(context.Background(), `CREATE TRIGGER fail_claim BEFORE UPDATE ON notification_outbox
			FOR EACH ROW EXECUTE FUNCTION fail_claim()`); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Claim(context.Background(), 1, time.Second); err == nil {
			t.Fatal("failed claim update accepted")
		}
		var status string
		if err := pool.QueryRow(context.Background(), `SELECT status FROM notification_outbox WHERE id=$1`, id).Scan(&status); err != nil || status != "accepted" {
			t.Fatalf("failed claim persisted: %s %v", status, err)
		}
	})
	t.Run("missing bot", func(t *testing.T) {
		store, pool, _ := fixture(t)
		if _, err := pool.Exec(context.Background(), `DROP TABLE telegram_bots CASCADE`); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Claim(context.Background(), 1, time.Second); err == nil {
			t.Fatal("claim accepted missing bot credential")
		}
	})
	t.Run("claim audit missing", func(t *testing.T) {
		store, pool, id := fixture(t)
		if _, err := pool.Exec(context.Background(), `DROP TABLE notification_audit`); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Claim(context.Background(), 1, time.Second); err == nil {
			t.Fatal("claim committed without audit")
		}
		var status string
		if err := pool.QueryRow(context.Background(), `SELECT status FROM notification_outbox WHERE id=$1`, id).Scan(&status); err != nil || status != "accepted" {
			t.Fatalf("unaudited claim persisted: %s %v", status, err)
		}
	})
	t.Run("expiry audit missing", func(t *testing.T) {
		store, pool, id := fixture(t)
		ctx := context.Background()
		claims, err := store.Claim(ctx, 1, time.Second)
		if err != nil || len(claims) != 1 {
			t.Fatalf("initial claim: %+v %v", claims, err)
		}
		if err := store.MarkDispatchStarted(ctx, claims[0]); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `UPDATE notification_outbox SET lease_until=now()-interval '1 second' WHERE id=$1`, id); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `DROP TABLE notification_audit`); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Claim(ctx, 1, time.Second); err == nil {
			t.Fatal("expiry committed without audit")
		}
		var status string
		if err := pool.QueryRow(ctx, `SELECT status FROM notification_outbox WHERE id=$1`, id).Scan(&status); err != nil || status != "processing" {
			t.Fatalf("unaudited expiry persisted: %s %v", status, err)
		}
	})
}

func TestDispatchWritesRollBackWhenOutboxOrAuditUnavailable(t *testing.T) {
	t.Run("outbox missing", func(t *testing.T) {
		store, pool, _ := fixture(t)
		claims, err := store.Claim(context.Background(), 1, time.Second)
		if err != nil || len(claims) != 1 {
			t.Fatalf("claim: %+v %v", claims, err)
		}
		if _, err := pool.Exec(context.Background(), `DROP TABLE notification_outbox`); err != nil {
			t.Fatal(err)
		}
		if err := store.MarkDispatchStarted(context.Background(), claims[0]); err == nil {
			t.Fatal("start accepted missing outbox")
		}
		if err := store.Complete(context.Background(), claims[0], "failed", 0); err == nil {
			t.Fatal("completion accepted missing outbox")
		}
	})
	t.Run("start audit missing", func(t *testing.T) {
		store, pool, id := fixture(t)
		claims, err := store.Claim(context.Background(), 1, time.Second)
		if err != nil || len(claims) != 1 {
			t.Fatalf("claim: %+v %v", claims, err)
		}
		if _, err := pool.Exec(context.Background(), `DROP TABLE notification_audit`); err != nil {
			t.Fatal(err)
		}
		if err := store.MarkDispatchStarted(context.Background(), claims[0]); err == nil {
			t.Fatal("start committed without audit")
		}
		var started *time.Time
		if err := pool.QueryRow(context.Background(), `SELECT dispatch_started_at FROM notification_outbox WHERE id=$1`, id).Scan(&started); err != nil || started != nil {
			t.Fatalf("unaudited start persisted: %v %v", started, err)
		}
	})
	t.Run("completion audit missing", func(t *testing.T) {
		store, pool, id := fixture(t)
		claims, err := store.Claim(context.Background(), 1, time.Second)
		if err != nil || len(claims) != 1 {
			t.Fatalf("claim: %+v %v", claims, err)
		}
		if err := store.MarkDispatchStarted(context.Background(), claims[0]); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(context.Background(), `DROP TABLE notification_audit`); err != nil {
			t.Fatal(err)
		}
		if err := store.Complete(context.Background(), claims[0], "failed", 0); err == nil {
			t.Fatal("completion committed without audit")
		}
		var status string
		if err := pool.QueryRow(context.Background(), `SELECT status FROM notification_outbox WHERE id=$1`, id).Scan(&status); err != nil || status != "processing" {
			t.Fatalf("unaudited completion persisted: %s %v", status, err)
		}
	})
}

func TestClaimDueRespectsCanceledContext(t *testing.T) {
	_, pool, _ := fixture(t)
	tx, err := pool.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := claimDue(ctx, tx, 1, time.Second, false, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled claim query: %v", err)
	}
}

type ambiguousGateway struct {
	randomIDs []int64
	failFirst bool
}

func (g *ambiguousGateway) Send(_ context.Context, claim dispatch.Claim) (int64, error) {
	g.randomIDs = append(g.randomIDs, claim.RandomID)
	if g.failFirst && len(g.randomIDs) == 1 {
		return 0, errors.New("response lost after Telegram may have accepted the send")
	}
	return 42, nil
}

func TestMTProtoAmbiguousRetryPreservesIdentityAndReceipt(t *testing.T) {
	_, pool, id := fixture(t)
	store := NewDedup(pool, 3)
	gw := &ambiguousGateway{failFirst: true}
	worker := dispatch.New(store, gw, 30*time.Second, 1,
		dispatch.Policy{MaxSendAttempts: 3, RetryAmbiguous: true})
	ctx := context.Background()
	if count, err := worker.RunOnce(ctx); err != nil || count != 1 {
		t.Fatalf("first attempt: count=%d err=%v", count, err)
	}
	var status string
	var completed *time.Time
	if err := pool.QueryRow(ctx, `SELECT status,completed_at FROM notification_outbox WHERE id=$1`, id).Scan(&status, &completed); err != nil || status != "uncertain" || completed != nil {
		t.Fatalf("ambiguous receipt: status=%s completed=%v err=%v", status, completed, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE notification_outbox SET next_attempt_at=now()-interval '1 second' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	// A new worker instance exercises the persisted identity after restart.
	restarted := dispatch.New(NewDedup(pool, 3), gw, 30*time.Second, 1,
		dispatch.Policy{MaxSendAttempts: 3, RetryAmbiguous: true})
	if count, err := restarted.RunOnce(ctx); err != nil || count != 1 {
		t.Fatalf("restart attempt: count=%d err=%v", count, err)
	}
	if len(gw.randomIDs) != 2 || gw.randomIDs[0] == 0 || gw.randomIDs[0] != gw.randomIDs[1] {
		t.Fatalf("random identity changed across retry: %v", gw.randomIDs)
	}
	var messageID int64
	if err := pool.QueryRow(ctx, `SELECT status,telegram_message_id FROM notification_outbox WHERE id=$1`, id).Scan(&status, &messageID); err != nil || status != "delivered" || messageID != 42 {
		t.Fatalf("receipt did not converge: status=%s message=%d err=%v", status, messageID, err)
	}
	var deliveredAudit int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM notification_audit WHERE target_id=$1 AND action='delivered'`, id).Scan(&deliveredAudit); err != nil || deliveredAudit != 1 {
		t.Fatalf("terminal audit count=%d err=%v", deliveredAudit, err)
	}
}

func TestMTProtoExpiredSendFencesLateResultAndConcurrentReclaim(t *testing.T) {
	_, pool, id := fixture(t)
	store := NewDedup(pool, 3)
	ctx := context.Background()
	first, err := store.Claim(ctx, 1, 30*time.Second)
	if err != nil || len(first) != 1 {
		t.Fatalf("first claim: %+v %v", first, err)
	}
	if err := store.MarkDispatchStarted(ctx, first[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE notification_outbox SET lease_until=now()-interval '1 second' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Claim(ctx, 1, 30*time.Second); err != nil { // Expires the old lease.
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE notification_outbox SET next_attempt_at=now()-interval '1 second' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	results := make(chan []dispatch.Claim, 2)
	problems := make(chan error, 2)
	var group sync.WaitGroup
	for range 2 {
		group.Add(1)
		go func() {
			defer group.Done()
			claims, err := store.Claim(ctx, 1, 30*time.Second)
			results <- claims
			problems <- err
		}()
	}
	group.Wait()
	close(results)
	close(problems)
	for problem := range problems {
		if problem != nil {
			t.Fatal(problem)
		}
	}
	var second []dispatch.Claim
	for claims := range results {
		second = append(second, claims...)
	}
	if len(second) != 1 || second[0].RandomID != first[0].RandomID || second[0].Token == first[0].Token {
		t.Fatalf("concurrent reclaim changed identity or owner: %+v", second)
	}
	if err := store.MarkDispatchStarted(ctx, second[0]); err != nil {
		t.Fatal(err)
	}
	if err := store.Complete(ctx, second[0], "delivered", 42); err != nil {
		t.Fatal(err)
	}
	if err := store.Complete(ctx, first[0], "failed", 0); !errors.Is(err, dispatch.ErrStaleClaim) {
		t.Fatalf("late result overwrote current result: %v", err)
	}
	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM notification_outbox WHERE id=$1`, id).Scan(&status); err != nil || status != "delivered" {
		t.Fatalf("terminal state=%s err=%v", status, err)
	}
}

func TestLegacyBotAPIUncertainCannotEnterMTProtoRetry(t *testing.T) {
	legacy, pool, id := fixture(t)
	ctx := context.Background()
	claims, err := legacy.Claim(ctx, 1, 30*time.Second)
	if err != nil || len(claims) != 1 {
		t.Fatalf("legacy claim: %+v %v", claims, err)
	}
	if err := legacy.MarkDispatchStarted(ctx, claims[0]); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Complete(ctx, claims[0], "uncertain", 0); err != nil {
		t.Fatal(err)
	}
	if claims, err := NewDedup(pool, 3).Claim(ctx, 1, 30*time.Second); err != nil || len(claims) != 0 {
		t.Fatalf("legacy ambiguous send was replayed: %+v %v", claims, err)
	}
	var transport string
	if err := pool.QueryRow(ctx, `SELECT telegram_transport FROM notification_outbox WHERE id=$1`, id).Scan(&transport); err != nil || transport != "bot_api" {
		t.Fatalf("legacy transport=%s err=%v", transport, err)
	}
}

func TestMTProtoRetryKeepsOriginalPeerAfterDestinationRevalidation(t *testing.T) {
	_, pool, id := fixture(t)
	store := NewDedup(pool, 3)
	ctx := context.Background()
	first, err := store.Claim(ctx, 1, 30*time.Second)
	if err != nil || len(first) != 1 || first[0].ChatID != "-100123" || first[0].ChatType != "channel" {
		t.Fatalf("initial peer: %+v %v", first, err)
	}
	if err := store.MarkDispatchStarted(ctx, first[0]); err != nil {
		t.Fatal(err)
	}
	if err := store.Ambiguous(ctx, first[0], time.Second, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE telegram_destinations SET chat_id='-100999',chat_type='supergroup' WHERE id=$1`, first[0].DestinationID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE notification_outbox SET next_attempt_at=now()-interval '1 second' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	retry, err := store.Claim(ctx, 1, 30*time.Second)
	if err != nil || len(retry) != 1 || retry[0].RandomID != first[0].RandomID ||
		retry[0].ChatID != first[0].ChatID || retry[0].ChatType != first[0].ChatType {
		t.Fatalf("retry changed peer or random ID: first=%+v retry=%+v err=%v", first, retry, err)
	}
}

func TestUncertainReceiptSurvivesPacingRestartAndLaterFloodWait(t *testing.T) {
	_, pool, id := fixture(t)
	store := NewDedup(pool, 3)
	ctx := context.Background()
	first, err := store.Claim(ctx, 1, 30*time.Second)
	if err != nil || len(first) != 1 {
		t.Fatalf("initial claim: %+v %v", first, err)
	}
	if err := store.MarkDispatchStarted(ctx, first[0]); err != nil {
		t.Fatal(err)
	}
	if err := store.Ambiguous(ctx, first[0], time.Second, 3); err != nil {
		t.Fatal(err)
	}
	forceDue := func() {
		t.Helper()
		if _, err := pool.Exec(ctx, `UPDATE notification_outbox SET next_attempt_at=now()-interval '1 second' WHERE id=$1`, id); err != nil {
			t.Fatal(err)
		}
	}
	forceDue()
	second, err := store.Claim(ctx, 1, 30*time.Second)
	if err != nil || len(second) != 1 || !second[0].WasUncertain {
		t.Fatalf("retry lost uncertainty: %+v %v", second, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE notification_outbox SET lease_until=now()-interval '1 second' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	third, err := store.Claim(ctx, 1, 30*time.Second)
	if err != nil || len(third) != 1 || !third[0].WasUncertain {
		t.Fatalf("pre-dispatch restart lost uncertainty: %+v %v", third, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO notification_rate_limits(scope,entity_id,next_at)
		VALUES('bot',$1,now()+interval '1 minute') ON CONFLICT(scope,entity_id) DO UPDATE SET next_at=EXCLUDED.next_at`, third[0].BotID); err != nil {
		t.Fatal(err)
	}
	if ready, err := store.Reserve(ctx, third[0], time.Second, time.Second); err != nil || ready {
		t.Fatalf("paced retry should wait: ready=%v err=%v", ready, err)
	}
	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM notification_outbox WHERE id=$1`, id).Scan(&status); err != nil || status != "uncertain" {
		t.Fatalf("pacing erased uncertain receipt: status=%s err=%v", status, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE notification_rate_limits SET next_at=now()-interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	forceDue()
	fourth, err := store.Claim(ctx, 1, 30*time.Second)
	if err != nil || len(fourth) != 1 || !fourth[0].WasUncertain {
		t.Fatalf("paced claim lost uncertainty: %+v %v", fourth, err)
	}
	if err := store.MarkDispatchStarted(ctx, fourth[0]); err != nil {
		t.Fatal(err)
	}
	if err := store.RetryAfter(ctx, fourth[0], time.Second, 3); err != nil {
		t.Fatal(err)
	}
	var completed *time.Time
	if err := pool.QueryRow(ctx, `SELECT status,completed_at FROM notification_outbox WHERE id=$1`, id).Scan(&status, &completed); err != nil || status != "uncertain" || completed != nil {
		t.Fatalf("429 erased prior uncertainty: status=%s completed=%v err=%v", status, completed, err)
	}
	forceDue()
	fifth, err := store.Claim(ctx, 1, 30*time.Second)
	if err != nil || len(fifth) != 1 || !fifth[0].WasUncertain {
		t.Fatalf("bounded final claim lost uncertainty: %+v %v", fifth, err)
	}
	if err := store.MarkDispatchStarted(ctx, fifth[0]); err != nil {
		t.Fatal(err)
	}
	if err := store.RetryAfter(ctx, fifth[0], time.Second, 3); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT status,completed_at FROM notification_outbox WHERE id=$1`, id).Scan(&status, &completed); err != nil || status != "uncertain" || completed == nil {
		t.Fatalf("exhausted flood wait falsely failed or reopened receipt: status=%s completed=%v err=%v", status, completed, err)
	}
}

func TestReducedAttemptBudgetCannotReclaimUncertainWork(t *testing.T) {
	_, pool, id := fixture(t)
	ctx := context.Background()
	store := NewDedup(pool, 3)
	claims, err := store.Claim(ctx, 1, 30*time.Second)
	if err != nil || len(claims) != 1 {
		t.Fatalf("claim: %+v %v", claims, err)
	}
	if err := store.MarkDispatchStarted(ctx, claims[0]); err != nil {
		t.Fatal(err)
	}
	if err := store.Ambiguous(ctx, claims[0], time.Second, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE notification_outbox SET next_attempt_at=now()-interval '1 second' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	// A restarted worker with a lower MAX_SEND_ATTEMPTS must not send again.
	reduced := NewDedup(pool, 1)
	if claims, err := reduced.Claim(ctx, 1, 30*time.Second); err != nil || len(claims) != 0 {
		t.Fatalf("budget reduction permitted another send: %+v %v", claims, err)
	}
	var status string
	var completed *time.Time
	if err := pool.QueryRow(ctx, `SELECT status,completed_at FROM notification_outbox WHERE id=$1`, id).Scan(&status, &completed); err != nil || status != "uncertain" || completed == nil {
		t.Fatalf("exhausted receipt not terminal: status=%s completed=%v err=%v", status, completed, err)
	}
}

func TestStoreRejectsFailedTerminalAfterEarlierUncertainSend(t *testing.T) {
	_, pool, id := fixture(t)
	store := NewDedup(pool, 3)
	ctx := context.Background()
	first, err := store.Claim(ctx, 1, 30*time.Second)
	if err != nil || len(first) != 1 {
		t.Fatalf("first claim: %+v %v", first, err)
	}
	if err := store.MarkDispatchStarted(ctx, first[0]); err != nil {
		t.Fatal(err)
	}
	if err := store.Ambiguous(ctx, first[0], time.Second, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE notification_outbox SET next_attempt_at=now()-interval '1 second' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	retry, err := store.Claim(ctx, 1, 30*time.Second)
	if err != nil || len(retry) != 1 {
		t.Fatalf("retry claim: %+v %v", retry, err)
	}
	if err := store.MarkDispatchStarted(ctx, retry[0]); err != nil {
		t.Fatal(err)
	}
	if err := store.Complete(ctx, retry[0], "failed", 0); !errors.Is(err, dispatch.ErrStaleClaim) {
		t.Fatalf("store accepted false failure after prior uncertainty: %v", err)
	}
	if err := store.Complete(ctx, retry[0], "uncertain", 0); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM notification_outbox WHERE id=$1`, id).Scan(&status); err != nil || status != "uncertain" {
		t.Fatalf("truthful terminal state lost: %s %v", status, err)
	}
}

func TestReducedBudgetFinalizationRollsBackOnAuditFailure(t *testing.T) {
	_, pool, id := fixture(t)
	ctx := context.Background()
	store := NewDedup(pool, 3)
	claims, err := store.Claim(ctx, 1, 30*time.Second)
	if err != nil || len(claims) != 1 {
		t.Fatalf("claim: %+v %v", claims, err)
	}
	if err := store.MarkDispatchStarted(ctx, claims[0]); err != nil {
		t.Fatal(err)
	}
	if err := store.Ambiguous(ctx, claims[0], time.Second, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DROP TABLE notification_audit`); err != nil {
		t.Fatal(err)
	}
	if _, err := NewDedup(pool, 1).Claim(ctx, 1, 30*time.Second); err == nil {
		t.Fatal("budget finalization committed without audit")
	}
	var completed *time.Time
	if err := pool.QueryRow(ctx, `SELECT completed_at FROM notification_outbox WHERE id=$1`, id).Scan(&completed); err != nil || completed != nil {
		t.Fatalf("unaudited finalization persisted: completed=%v err=%v", completed, err)
	}
}

func TestBudgetFinalizationQueryFailureIsNotHidden(t *testing.T) {
	_, pool, _ := fixture(t)
	ctx := context.Background()
	// The preceding lease-expiry query does not use accepted_at; the budget
	// query does. This verifies a broken migration never silently claims work.
	if _, err := pool.Exec(ctx, `ALTER TABLE notification_outbox DROP COLUMN accepted_at`); err != nil {
		t.Fatal(err)
	}
	if _, err := NewDedup(pool, 3).Claim(ctx, 1, 30*time.Second); err == nil {
		t.Fatal("broken budget query was ignored")
	}
}

func TestAmbiguousRetryRejectsUnsafeOrStaleClaims(t *testing.T) {
	_, pool, _ := fixture(t)
	ctx := context.Background()
	store := NewDedup(pool, 3)
	if err := New(pool).Ambiguous(ctx, dispatch.Claim{}, time.Second, 3); err == nil {
		t.Fatal("Bot API store accepted ambiguous retry")
	}
	if err := store.Ambiguous(ctx, dispatch.Claim{}, 0, 3); err == nil {
		t.Fatal("zero retry delay accepted")
	}
	if err := store.Ambiguous(ctx, dispatch.Claim{}, time.Second, 0); err == nil {
		t.Fatal("zero attempt limit accepted")
	}
	if err := store.Ambiguous(ctx, dispatch.Claim{}, time.Second, 21); err == nil {
		t.Fatal("oversized attempt limit accepted")
	}
	claims, err := store.Claim(ctx, 1, 30*time.Second)
	if err != nil || len(claims) != 1 {
		t.Fatalf("claim: %+v %v", claims, err)
	}
	if err := store.MarkDispatchStarted(ctx, claims[0]); err != nil {
		t.Fatal(err)
	}
	stale := claims[0]
	stale.Token = "00000000-0000-0000-0000-000000000000"
	if err := store.Ambiguous(ctx, stale, time.Second, 3); !errors.Is(err, dispatch.ErrStaleClaim) {
		t.Fatalf("stale token accepted: %v", err)
	}
	badID := claims[0]
	badID.ID = "invalid-uuid"
	if err := store.Ambiguous(ctx, badID, time.Second, 3); err == nil || errors.Is(err, dispatch.ErrStaleClaim) {
		t.Fatalf("SQL error hidden as stale claim: %v", err)
	}
	pool.Close()
	if err := store.Ambiguous(ctx, claims[0], time.Second, 3); err == nil {
		t.Fatal("closed pool accepted ambiguous result")
	}
}

func TestAmbiguousExhaustionIsTerminalAndAuditFailureRollsBack(t *testing.T) {
	t.Run("exhaustion", func(t *testing.T) {
		_, pool, id := fixture(t)
		store := NewDedup(pool, 1)
		ctx := context.Background()
		claims, err := store.Claim(ctx, 1, 30*time.Second)
		if err != nil || len(claims) != 1 {
			t.Fatalf("claim: %+v %v", claims, err)
		}
		if err := store.MarkDispatchStarted(ctx, claims[0]); err != nil {
			t.Fatal(err)
		}
		if err := store.Ambiguous(ctx, claims[0], time.Second, 1); err != nil {
			t.Fatal(err)
		}
		var status string
		var completed *time.Time
		if err := pool.QueryRow(ctx, `SELECT status,completed_at FROM notification_outbox WHERE id=$1`, id).Scan(&status, &completed); err != nil || status != "uncertain" || completed == nil {
			t.Fatalf("exhausted receipt: status=%s completed=%v err=%v", status, completed, err)
		}
		if claims, err := store.Claim(ctx, 1, 30*time.Second); err != nil || len(claims) != 0 {
			t.Fatalf("exhausted notification was retried: %+v %v", claims, err)
		}
	})
	t.Run("audit rollback", func(t *testing.T) {
		_, pool, id := fixture(t)
		store := NewDedup(pool, 3)
		ctx := context.Background()
		claims, err := store.Claim(ctx, 1, 30*time.Second)
		if err != nil || len(claims) != 1 {
			t.Fatalf("claim: %+v %v", claims, err)
		}
		if err := store.MarkDispatchStarted(ctx, claims[0]); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `DROP TABLE notification_audit`); err != nil {
			t.Fatal(err)
		}
		if err := store.Ambiguous(ctx, claims[0], time.Second, 3); err == nil {
			t.Fatal("state transition committed without audit")
		}
		var status string
		if err := pool.QueryRow(ctx, `SELECT status FROM notification_outbox WHERE id=$1`, id).Scan(&status); err != nil || status != "processing" {
			t.Fatalf("transition failed to roll back: status=%s err=%v", status, err)
		}
	})
}

func TestTwoReplicasShareBotAndDestinationPacing_AC1(t *testing.T) {
	store, pool, _ := fixture(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO notification_outbox(producer_id,destination_id,text)
		SELECT producer_id,destination_id,'second' FROM notification_outbox LIMIT 1`); err != nil {
		t.Fatal(err)
	}
	var botID string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM telegram_bots LIMIT 1`).Scan(&botID); err != nil {
		t.Fatal(err)
	}
	box := registry.NewAESBox([32]byte{1})
	sealed, err := box.Seal("123:token")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE telegram_bots SET token_ciphertext=$1 WHERE id=$2`, sealed, botID); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var sent []time.Time
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		sent = append(sent, time.Now())
		mu.Unlock()
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":42}}`))
	}))
	defer server.Close()
	policy := dispatch.Policy{BotInterval: 200 * time.Millisecond, DestinationInterval: 350 * time.Millisecond, MaxSendAttempts: 3}
	worker1 := dispatch.New(store, telegram.New(server.URL, box), 30*time.Second, 1, policy)
	worker2 := dispatch.New(New(pool), telegram.New(server.URL, box), 30*time.Second, 1, policy)
	var group sync.WaitGroup
	for _, worker := range []*dispatch.Worker{worker1, worker2} {
		group.Add(1)
		go func(worker *dispatch.Worker) {
			defer group.Done()
			if _, err := worker.RunOnce(ctx); err != nil {
				t.Errorf("replica dispatch: %v", err)
			}
		}(worker)
	}
	group.Wait()
	mu.Lock()
	firstCount := len(sent)
	mu.Unlock()
	if firstCount != 1 {
		t.Fatalf("concurrent replicas sent %d before pacing interval", firstCount)
	}
	if count, err := worker2.RunOnce(ctx); err != nil || count != 0 {
		t.Fatalf("due work sent early: count=%d err=%v", count, err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if count, err := worker1.RunOnce(ctx); err != nil {
			t.Fatal(err)
		} else if count == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("paced notification never became due")
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(sent) != 2 || sent[1].Sub(sent[0]) < 300*time.Millisecond {
		t.Fatalf("shared pacing not enforced: %v", sent)
	}
}

func TestBotPacingAppliesAcrossDifferentDestinations_AC1(t *testing.T) {
	store, pool, firstID := fixture(t)
	ctx := context.Background()
	var botID, producerID, secondDestinationID, secondID string
	if err := pool.QueryRow(ctx, `SELECT b.id::text,o.producer_id::text FROM telegram_bots b
		JOIN telegram_destinations d ON d.bot_id=b.id
		JOIN notification_outbox o ON o.destination_id=d.id WHERE o.id=$1`, firstID).Scan(&botID, &producerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO telegram_destinations(bot_id,chat_id,chat_type,status)
		VALUES($1,'-100124','channel','active') RETURNING id::text`, botID).Scan(&secondDestinationID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO notification_outbox(producer_id,destination_id,text)
		VALUES($1,$2,'second') RETURNING id::text`, producerID, secondDestinationID).Scan(&secondID); err != nil {
		t.Fatal(err)
	}
	claims, err := store.Claim(ctx, 2, 30*time.Second)
	if err != nil || len(claims) != 2 {
		t.Fatalf("two destinations: %+v %v", claims, err)
	}
	first, second := claims[0], claims[1]
	if first.BotID != second.BotID || first.DestinationID == second.DestinationID {
		t.Fatalf("fixture did not share one bot across destinations: %+v %+v", first, second)
	}
	ready, err := store.Reserve(ctx, first, 450*time.Millisecond, 100*time.Millisecond)
	if err != nil || !ready {
		t.Fatalf("first bot slot: ready=%v err=%v", ready, err)
	}
	ready, err = New(pool).Reserve(ctx, second, 450*time.Millisecond, 100*time.Millisecond)
	if err != nil || ready {
		t.Fatalf("second destination bypassed bot slot: ready=%v err=%v", ready, err)
	}
	var status string
	var due time.Time
	if err := pool.QueryRow(ctx, `SELECT status,next_attempt_at FROM notification_outbox WHERE id=$1`, second.ID).Scan(&status, &due); err != nil || status != "accepted" || !due.After(time.Now()) {
		t.Fatalf("bot-paced receipt: status=%s due=%s err=%v", status, due, err)
	}
}

func TestTelegram429SchedulesRetryThenExhausts_AC2_AC3(t *testing.T) {
	store, pool, id := fixture(t)
	ctx := context.Background()
	box := registry.NewAESBox([32]byte{1})
	sealed, err := box.Seal("123:token")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE telegram_bots SET token_ciphertext=$1`, sealed); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var calls []time.Time
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		calls = append(calls, time.Now())
		mu.Unlock()
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"ok":false,"parameters":{"retry_after":1}}`))
	}))
	defer server.Close()
	worker := dispatch.New(store, telegram.New(server.URL, box), 30*time.Second, 1,
		dispatch.Policy{BotInterval: 100 * time.Millisecond, DestinationInterval: 100 * time.Millisecond, MaxSendAttempts: 2})
	if count, err := worker.RunOnce(ctx); err != nil || count != 1 {
		t.Fatalf("first 429: %d %v", count, err)
	}
	var status, reason string
	var attempts int
	if err := pool.QueryRow(ctx, `SELECT status,coalesce(failure_reason,''),send_attempt_count FROM notification_outbox WHERE id=$1`, id).Scan(&status, &reason, &attempts); err != nil || status != "accepted" || reason != "" || attempts != 1 {
		t.Fatalf("retry receipt: status=%s reason=%s attempts=%d err=%v", status, reason, attempts, err)
	}
	if count, err := worker.RunOnce(ctx); err != nil || count != 0 {
		t.Fatalf("429 retried early: %d %v", count, err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		if count, err := worker.RunOnce(ctx); err != nil {
			t.Fatal(err)
		} else if count == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("429 retry never became due")
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	if len(calls) != 2 || calls[1].Sub(calls[0]) < 950*time.Millisecond {
		t.Fatalf("429 retry violated retry_after: %v", calls)
	}
	mu.Unlock()
	if err := pool.QueryRow(ctx, `SELECT status,coalesce(failure_reason,''),send_attempt_count FROM notification_outbox WHERE id=$1`, id).Scan(&status, &reason, &attempts); err != nil || status != "failed" || reason != "rate_limit_exhausted" || attempts != 2 {
		t.Fatalf("exhausted receipt: status=%s reason=%s attempts=%d err=%v", status, reason, attempts, err)
	}
	if count, err := worker.RunOnce(ctx); err != nil || count != 0 {
		t.Fatalf("exhausted work reclaimed: %d %v", count, err)
	}
	var audits int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM notification_audit WHERE target_id=$1 AND action IN ('retry_scheduled','retry_exhausted')`, id).Scan(&audits); err != nil || audits != 2 {
		t.Fatalf("retry audit: %d %v", audits, err)
	}
}

func TestPacingRejectsStaleClaimsAndInvalidRetryPolicy(t *testing.T) {
	store, _, _ := fixture(t)
	ctx := context.Background()
	claims, err := store.Claim(ctx, 1, 30*time.Second)
	if err != nil || len(claims) != 1 {
		t.Fatalf("claim: %+v %v", claims, err)
	}
	if _, err := store.Reserve(ctx, claims[0], -time.Second, 0); err == nil {
		t.Fatal("invalid pace accepted")
	}
	if err := store.RetryAfter(ctx, claims[0], 0, 2); err == nil {
		t.Fatal("invalid retry delay accepted")
	}
	if err := store.RetryAfter(ctx, claims[0], time.Second, 0); err == nil {
		t.Fatal("invalid retry budget accepted")
	}
	stale := claims[0]
	stale.Token = "00000000-0000-0000-0000-000000000000"
	if _, err := store.Reserve(ctx, stale, 0, 0); !errors.Is(err, dispatch.ErrStaleClaim) {
		t.Fatalf("stale reservation accepted: %v", err)
	}
	if err := store.RetryAfter(ctx, stale, time.Second, 2); !errors.Is(err, dispatch.ErrStaleClaim) {
		t.Fatalf("stale 429 accepted: %v", err)
	}
}

func pacingClaim(t *testing.T) (*Store, *pgxpool.Pool, dispatch.Claim) {
	t.Helper()
	store, pool, _ := fixture(t)
	claims, err := store.Claim(context.Background(), 1, 30*time.Second)
	if err != nil || len(claims) != 1 {
		t.Fatalf("claim: %+v %v", claims, err)
	}
	return store, pool, claims[0]
}

func failOnUpdate(t *testing.T, pool *pgxpool.Pool, table, condition string) {
	t.Helper()
	ctx := context.Background()
	if _, err := pool.Exec(ctx, fmt.Sprintf(`CREATE FUNCTION fail_update() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN IF %s THEN RAISE EXCEPTION 'injected update failure'; END IF; RETURN NEW; END $$`, condition)); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `CREATE TRIGGER fail_update BEFORE UPDATE ON `+table+` FOR EACH ROW EXECUTE FUNCTION fail_update()`); err != nil {
		t.Fatal(err)
	}
}

func TestReserveRollsBackAtEveryDatabaseBoundary(t *testing.T) {
	t.Run("begin", func(t *testing.T) {
		store, pool, claim := pacingClaim(t)
		pool.Close()
		if _, err := store.Reserve(context.Background(), claim, 0, 0); err == nil {
			t.Fatal("closed pool accepted reservation")
		}
	})
	t.Run("advisory lock", func(t *testing.T) {
		store, pool, claim := pacingClaim(t)
		tx, err := pool.Begin(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(context.Background()) }()
		if _, err := tx.Exec(context.Background(), `SELECT pg_advisory_xact_lock(1246642004,11)`); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		defer cancel()
		if _, err := store.Reserve(ctx, claim, 0, 0); err == nil {
			t.Fatal("locked reservation succeeded")
		}
	})
	t.Run("claim query", func(t *testing.T) {
		store, pool, claim := pacingClaim(t)
		if _, err := pool.Exec(context.Background(), `DROP TABLE notification_outbox`); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Reserve(context.Background(), claim, 0, 0); err == nil {
			t.Fatal("missing outbox accepted")
		}
	})
	t.Run("slot insert", func(t *testing.T) {
		store, pool, claim := pacingClaim(t)
		if _, err := pool.Exec(context.Background(), `DROP TABLE notification_rate_limits`); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Reserve(context.Background(), claim, 0, 0); err == nil {
			t.Fatal("missing slots accepted")
		}
	})
	t.Run("slot lookup", func(t *testing.T) {
		store, pool, claim := pacingClaim(t)
		if _, err := pool.Exec(context.Background(), `CREATE FUNCTION skip_slot() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$`); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(context.Background(), `CREATE TRIGGER skip_slot BEFORE INSERT ON notification_rate_limits FOR EACH ROW EXECUTE FUNCTION skip_slot()`); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Reserve(context.Background(), claim, 0, 0); err == nil {
			t.Fatal("missing slot rows accepted")
		}
	})
	t.Run("slot update", func(t *testing.T) {
		store, pool, claim := pacingClaim(t)
		failOnUpdate(t, pool, "notification_rate_limits", "true")
		if _, err := store.Reserve(context.Background(), claim, time.Second, time.Second); err == nil {
			t.Fatal("failed slot update accepted")
		}
	})
	for _, tc := range []struct {
		name, table, condition string
		dropAudit              bool
	}{
		{"release update", "notification_outbox", "NEW.status='accepted'", false},
		{"release audit", "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, pool, claim := pacingClaim(t)
			if _, err := pool.Exec(context.Background(), `INSERT INTO notification_rate_limits(scope,entity_id,next_at) VALUES('bot',$1,clock_timestamp()+interval '10 seconds')`, claim.BotID); err != nil {
				t.Fatal(err)
			}
			if tc.dropAudit {
				if _, err := pool.Exec(context.Background(), `DROP TABLE notification_audit`); err != nil {
					t.Fatal(err)
				}
			} else {
				failOnUpdate(t, pool, tc.table, tc.condition)
			}
			if _, err := store.Reserve(context.Background(), claim, time.Second, time.Second); err == nil {
				t.Fatal("failed paced release accepted")
			}
		})
	}
}

func TestRetryAfterRollsBackAtEveryDatabaseBoundary(t *testing.T) {
	prepare := func(t *testing.T) (*Store, *pgxpool.Pool, dispatch.Claim) {
		t.Helper()
		store, pool, claim := pacingClaim(t)
		if err := store.MarkDispatchStarted(context.Background(), claim); err != nil {
			t.Fatal(err)
		}
		return store, pool, claim
	}
	t.Run("begin", func(t *testing.T) {
		store, pool, claim := prepare(t)
		pool.Close()
		if err := store.RetryAfter(context.Background(), claim, time.Second, 2); err == nil {
			t.Fatal("closed pool accepted retry")
		}
	})
	t.Run("advisory lock", func(t *testing.T) {
		store, pool, claim := prepare(t)
		tx, err := pool.Begin(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(context.Background()) }()
		if _, err := tx.Exec(context.Background(), `SELECT pg_advisory_xact_lock(1246642004,11)`); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		defer cancel()
		if err := store.RetryAfter(ctx, claim, time.Second, 2); err == nil {
			t.Fatal("locked retry succeeded")
		}
	})
	t.Run("claim query", func(t *testing.T) {
		store, pool, claim := prepare(t)
		if _, err := pool.Exec(context.Background(), `DROP TABLE notification_outbox`); err != nil {
			t.Fatal(err)
		}
		if err := store.RetryAfter(context.Background(), claim, time.Second, 2); err == nil {
			t.Fatal("missing outbox accepted")
		}
	})
	t.Run("slot insert", func(t *testing.T) {
		store, pool, claim := prepare(t)
		if _, err := pool.Exec(context.Background(), `DROP TABLE notification_rate_limits`); err != nil {
			t.Fatal(err)
		}
		if err := store.RetryAfter(context.Background(), claim, time.Second, 2); err == nil {
			t.Fatal("missing slots accepted")
		}
	})
	t.Run("receipt update", func(t *testing.T) {
		store, pool, claim := prepare(t)
		failOnUpdate(t, pool, "notification_outbox", "true")
		if err := store.RetryAfter(context.Background(), claim, time.Second, 2); err == nil {
			t.Fatal("failed receipt update accepted")
		}
	})
	t.Run("audit", func(t *testing.T) {
		store, pool, claim := prepare(t)
		if _, err := pool.Exec(context.Background(), `DROP TABLE notification_audit`); err != nil {
			t.Fatal(err)
		}
		if err := store.RetryAfter(context.Background(), claim, time.Second, 2); err == nil {
			t.Fatal("missing audit accepted")
		}
	})
}
