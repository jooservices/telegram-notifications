//go:build live

package mtproto

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/jooservices/telegram-notifications/internal/dispatch"
	"github.com/jooservices/telegram-notifications/internal/registry"
)

// This opt-in test sends one real text to a private chat. The caller must
// supply a bot/chat it is authorized to use; secrets never appear in output.
func TestLiveNumericPrivatePeer(t *testing.T) {
	appID, err := strconv.Atoi(os.Getenv("JOOTN_LIVE_APP_ID"))
	if err != nil || appID <= 0 || os.Getenv("JOOTN_LIVE_APP_HASH") == "" || os.Getenv("JOOTN_LIVE_BOT_TOKEN") == "" || os.Getenv("JOOTN_LIVE_CHAT_ID") == "" {
		t.Fatal("live MTProto test credentials are required")
	}
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		t.Fatal(err)
	}
	randomID := int64(binary.LittleEndian.Uint64(nonce[:]))
	if randomID == 0 {
		randomID = 1
	}
	box := registry.NewAESBox([32]byte{1})
	sealed, err := box.Seal(os.Getenv("JOOTN_LIVE_BOT_TOKEN"))
	if err != nil {
		t.Fatal(err)
	}
	sessionRoot := t.TempDir()
	if err := os.Chmod(sessionRoot, 0700); err != nil {
		t.Fatal(err)
	}
	client, err := New(appID, os.Getenv("JOOTN_LIVE_APP_HASH"), sessionRoot, box)
	if err != nil {
		t.Fatal(err)
	}
	marker := fmt.Sprintf("JOOTN-12 numeric peer %d", time.Now().UnixNano())
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	messageID, err := client.Send(ctx, dispatch.Claim{
		BotID: "00000000-0000-4000-8000-000000000001", BotSecret: sealed,
		ChatID: os.Getenv("JOOTN_LIVE_CHAT_ID"), ChatType: "private",
		Text: marker, RandomID: randomID,
	})
	if err != nil || messageID <= 0 {
		t.Fatalf("numeric peer send failed: %v", err)
	}
	t.Logf("marker=%q telegram_message_id=%d", marker, messageID)
}
