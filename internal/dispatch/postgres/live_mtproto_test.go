//go:build integration && live

package postgres

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/jooservices/telegram-notifications/internal/dispatch/mtproto"
	"github.com/jooservices/telegram-notifications/internal/registry"
)

// Run only with an authorized test bot/chat and a guarded, isolated database.
// The first acknowledged result is deliberately discarded to model a response
// lost after Telegram accepted the send. The next process retries the same row.
func TestLiveMTProtoOutboxResponseLoss(t *testing.T) {
	if os.Getenv("JOOTN_LIVE_SEND") != "1" {
		t.Skip("explicit live send opt-in required")
	}
	token, chatID, hash := os.Getenv("JOOTN_LIVE_BOT_TOKEN"), os.Getenv("JOOTN_LIVE_CHAT_ID"), os.Getenv("JOOTN_LIVE_APP_HASH")
	appID, err := strconv.Atoi(os.Getenv("JOOTN_LIVE_APP_ID"))
	if err != nil || appID <= 0 || token == "" || chatID == "" || hash == "" {
		t.Fatal("live Telegram configuration is incomplete")
	}
	_, pool, id := fixture(t)
	box := registry.NewAESBox([32]byte{1})
	sealed, err := box.Seal(token)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `UPDATE telegram_bots SET token_ciphertext=$1`, sealed); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE telegram_destinations SET chat_id=$1,chat_type='private'`, chatID); err != nil {
		t.Fatal(err)
	}
	markerBytes := make([]byte, 8)
	if _, err := rand.Read(markerBytes); err != nil {
		t.Fatal(err)
	}
	marker := "JOOTN-12 outbox retry " + hex.EncodeToString(markerBytes)
	if _, err := pool.Exec(ctx, `UPDATE notification_outbox SET text=$2 WHERE id=$1`, id, marker); err != nil {
		t.Fatal(err)
	}
	sessionRoot := t.TempDir()
	if err := os.Chmod(sessionRoot, 0700); err != nil {
		t.Fatal(err)
	}
	gateway, err := mtproto.New(appID, hash, sessionRoot, box)
	if err != nil {
		t.Fatal(err)
	}
	store := NewDedup(pool, 3)
	first, err := store.Claim(ctx, 1, 30*time.Second)
	if err != nil || len(first) != 1 {
		t.Fatalf("first claim count=%d err=%v", len(first), err)
	}
	if err := store.MarkDispatchStarted(ctx, first[0]); err != nil {
		t.Fatal(err)
	}
	firstMessageID, err := gateway.Send(ctx, first[0])
	if err != nil || firstMessageID <= 0 {
		t.Fatalf("first Telegram send failed: %v", err)
	}
	// A crashed worker loses the acknowledgement before Complete. Advance only
	// this fixture row's lease; the new store recovers the same random_id.
	if _, err := pool.Exec(ctx, `UPDATE notification_outbox SET lease_until=now()-interval '1 second' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	restarted := NewDedup(pool, 3)
	if _, err := restarted.Claim(ctx, 1, 30*time.Second); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE notification_outbox SET next_attempt_at=now()-interval '1 second' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	second, err := restarted.Claim(ctx, 1, 30*time.Second)
	if err != nil || len(second) != 1 || second[0].RandomID != first[0].RandomID || second[0].Token == first[0].Token {
		t.Fatalf("retry did not preserve identity and fencing: count=%d err=%v", len(second), err)
	}
	if err := restarted.MarkDispatchStarted(ctx, second[0]); err != nil {
		t.Fatal(err)
	}
	secondMessageID, err := gateway.Send(ctx, second[0])
	if err != nil || secondMessageID != firstMessageID {
		t.Fatalf("Telegram did not map retry to one message: first=%d second=%d err=%v", firstMessageID, secondMessageID, err)
	}
	if err := restarted.Complete(ctx, second[0], "delivered", secondMessageID); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM notification_outbox WHERE id=$1`, id).Scan(&status); err != nil || status != "delivered" {
		t.Fatalf("receipt did not converge: status=%s err=%v", status, err)
	}
	fmt.Printf("live outbox marker=%s message_id=%d\n", marker, secondMessageID)
}
