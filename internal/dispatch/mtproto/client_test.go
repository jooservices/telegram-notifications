package mtproto

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/bot"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	"github.com/jooservices/telegram-notifications/internal/dispatch"
	"github.com/jooservices/telegram-notifications/internal/registry"
)

func TestMatchingUpdatesNeverConfuseNotifications(t *testing.T) {
	result := &tg.Updates{Updates: []tg.UpdateClass{
		&tg.UpdateMessageID{RandomID: 2, ID: 200},
		&tg.UpdateMessageID{RandomID: 1, ID: 100},
	}}
	if id, ok := messageIDFromUpdates(result, 1); !ok || id != 100 {
		t.Fatalf("wrong matching ID: %d %t", id, ok)
	}
	if id, ok := messageIDFromUpdates(result, 3); ok || id != 0 {
		t.Fatalf("unrelated mapping accepted: %d %t", id, ok)
	}
	if id, ok := messageIDFromUpdates(&tg.UpdateShortSentMessage{ID: 300}, 3); !ok || id != 300 {
		t.Fatalf("short response ID not scoped to request: %d %t", id, ok)
	}
	for _, result := range []tg.UpdatesClass{
		&tg.UpdatesCombined{Updates: []tg.UpdateClass{&tg.UpdateMessageID{RandomID: 3, ID: 301}}},
		&tg.UpdateShort{Update: &tg.UpdateMessageID{RandomID: 3, ID: 301}},
	} {
		if id, ok := messageIDFromUpdates(result, 3); !ok || id != 301 {
			t.Fatalf("variant mapping: %d %t", id, ok)
		}
	}
	if id, ok := messageIDFromUpdates(&tg.UpdateShortSentMessage{ID: 0}, 3); ok || id != 0 {
		t.Fatalf("zero short response accepted: %d %t", id, ok)
	}
	if id, ok := messageIDFromUpdates(nil, 3); ok || id != 0 {
		t.Fatalf("missing response accepted: %d %t", id, ok)
	}
}

func TestMTProtoClientConfigAndSessionLock(t *testing.T) {
	box := registry.NewAESBox([32]byte{1})
	if _, err := New(0, "hash", t.TempDir(), box); err == nil {
		t.Fatal("zero app ID accepted")
	}
	if _, err := New(1, "hash", "relative", box); err == nil {
		t.Fatal("relative session root accepted")
	}
	if _, err := New(1, "hash", t.TempDir(), nil); err == nil {
		t.Fatal("missing secret box accepted")
	}
	dir := filepath.Join(t.TempDir(), "bot")
	unlock, err := lockSession(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lockSession(dir); err == nil {
		t.Fatal("concurrent process could reuse session")
	}
	unlock()
	if release, err := lockSession(dir); err != nil {
		t.Fatalf("session did not unlock: %v", err)
	} else {
		release()
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := lockSession(dir); err == nil {
		t.Fatal("public session directory accepted")
	}
	if safeBotID("../escape") || !safeBotID("8fb26862-94f7-4e2b-b0aa-8f685fb11240") {
		t.Fatal("bot ID validation failed")
	}
	if safeBotID("8fb26862x94f7-4e2b-b0aa-8f685fb11240") || safeBotID("8fb26862-94f7-4e2b-b0aa-8f685fb1124z") {
		t.Fatal("malformed UUID accepted")
	}
	dir = filepath.Join(t.TempDir(), "session-with-directory-as-lock")
	if err := os.MkdirAll(filepath.Join(dir, ".lock"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := lockSession(dir); err == nil {
		t.Fatal("directory used as lock file")
	}
	file := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := privateDir(filepath.Join(file, "child")); err == nil {
		t.Fatal("mkdir below file succeeded")
	}
	private := t.TempDir()
	if err := os.Chmod(private, 0700); err != nil {
		t.Fatal(err)
	}
	previousEUID := currentEUID
	currentEUID = func() int { return os.Geteuid() + 1 }
	defer func() { currentEUID = previousEUID }()
	if err := privateDir(private); err == nil {
		t.Fatal("session owned by another UID accepted")
	}
}

func testClientAndClaim(t *testing.T) (*Client, dispatch.Claim) {
	t.Helper()
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	box := registry.NewAESBox([32]byte{1})
	secret, err := box.Seal("123456:fake-test-token")
	if err != nil {
		t.Fatal(err)
	}
	client, err := New(42, "0123456789abcdef0123456789abcdef", root, box)
	if err != nil {
		t.Fatal(err)
	}
	return client, dispatch.Claim{BotID: "00000000-0000-4000-8000-000000000001", BotSecret: secret,
		ChatID: "123456", ChatType: "private", Text: "test notification", RandomID: 1001}
}

func TestClientSendUsesPersistedIdentityAndMapsOnlyMatchingResult(t *testing.T) {
	client, claim := testClientAndClaim(t)
	closed := 0
	client.start = func(_ context.Context, appID int, hash, token, dir string) (session, error) {
		if appID != 42 || hash != "0123456789abcdef0123456789abcdef" || token != "123456:fake-test-token" || filepath.Base(dir) != claim.BotID {
			t.Fatal("wrong MTProto session inputs")
		}
		return gotdSession{send: func(_ context.Context, req *tg.MessagesSendMessageRequest) (tg.UpdatesClass, error) {
			peer, ok := req.Peer.(*tg.InputPeerUser)
			if !ok || peer.UserID != 123456 || peer.AccessHash != 0 || req.RandomID != claim.RandomID || req.Message != claim.Text {
				t.Fatalf("wrong MTProto request: %#v", req)
			}
			return &tg.Updates{Updates: []tg.UpdateClass{
				&tg.UpdateMessageID{RandomID: 9999, ID: 9},
				&tg.UpdateMessageID{RandomID: claim.RandomID, ID: 42},
			}}, nil
		}, close: func() error { closed++; return nil }}, nil
	}
	messageID, err := client.Send(context.Background(), claim)
	if err != nil || messageID != 42 || closed != 1 {
		t.Fatalf("send result: %d %v closed=%d", messageID, err, closed)
	}
}

func TestClientSendClassifiesErrorsWithoutFalseSuccess(t *testing.T) {
	for _, tt := range []struct {
		name     string
		err      error
		result   tg.UpdatesClass
		wantRate time.Duration
	}{
		{"network loss", errors.New("network unavailable"), nil, 0},
		{"duplicate inflight", tgerr.New(500, "RANDOM_ID_DUPLICATE"), nil, 0},
		{"flood wait", tgerr.New(420, "FLOOD_WAIT_3"), nil, 3 * time.Second},
		{"zero flood wait", tgerr.New(420, "FLOOD_WAIT_0"), nil, time.Second},
		{"unrelated mapping", nil, &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateMessageID{RandomID: 1, ID: 50}}}, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client, claim := testClientAndClaim(t)
			client.start = func(context.Context, int, string, string, string) (session, error) {
				return gotdSession{send: func(context.Context, *tg.MessagesSendMessageRequest) (tg.UpdatesClass, error) {
					return tt.result, tt.err
				}, close: func() error { return nil }}, nil
			}
			id, err := client.Send(context.Background(), claim)
			if id != 0 || err == nil {
				t.Fatalf("ambiguous result became delivered: %d %v", id, err)
			}
			var limited dispatch.RateLimitError
			if tt.wantRate > 0 {
				if !errors.As(err, &limited) || limited.Delay != tt.wantRate {
					t.Fatalf("flood wait lost: %v", err)
				}
			} else if errors.As(err, &limited) || errors.Is(err, dispatch.ErrDefiniteFailure) {
				t.Fatalf("ambiguous result misclassified: %v", err)
			}
		})
	}
}

func TestClientSendRejectsInvalidInputsAndUnavailableSession(t *testing.T) {
	for _, change := range []func(*Client, *dispatch.Claim){
		func(_ *Client, c *dispatch.Claim) { c.RandomID = 0 },
		func(_ *Client, c *dispatch.Claim) { c.BotID = "" },
		func(_ *Client, c *dispatch.Claim) { c.Text = "" },
		func(_ *Client, c *dispatch.Claim) { c.ChatID = "bad" },
		func(_ *Client, c *dispatch.Claim) { c.BotSecret = []byte("invalid") },
		func(_ *Client, c *dispatch.Claim) { c.BotID = "../unsafe" },
	} {
		client, claim := testClientAndClaim(t)
		change(client, &claim)
		if _, err := client.Send(context.Background(), claim); !errors.Is(err, dispatch.ErrDefiniteFailure) {
			t.Fatalf("invalid input not rejected: %v", err)
		}
	}
	client, claim := testClientAndClaim(t)
	if err := os.Chmod(client.sessionRoot, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Send(context.Background(), claim); err == nil || errors.Is(err, dispatch.ErrDefiniteFailure) {
		t.Fatalf("insecure root: %v", err)
	}
	client, claim = testClientAndClaim(t)
	dir := filepath.Join(client.sessionRoot, claim.BotID)
	unlock, err := lockSession(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if _, err := client.Send(context.Background(), claim); err == nil || errors.Is(err, dispatch.ErrDefiniteFailure) {
		t.Fatalf("busy session: %v", err)
	}
	client, claim = testClientAndClaim(t)
	client.start = func(context.Context, int, string, string, string) (session, error) {
		return nil, errors.New("login refused")
	}
	if _, err := client.Send(context.Background(), claim); err == nil || errors.Is(err, dispatch.ErrDefiniteFailure) {
		t.Fatalf("startup failure: %v", err)
	}
}

func TestStartSessionWrapsGotdWithoutNetwork(t *testing.T) {
	// A malformed token fails in gotd before dialing; the error is then
	// classified by Client.Send as an unavailable transport.
	if _, err := startSession(context.Background(), 1, "0123456789abcdef0123456789abcdef", "bad", t.TempDir()); err == nil {
		t.Fatal("gotd accepted invalid token")
	}
	previous := gotdStart
	defer func() { gotdStart = previous }()
	gotdStart = func(_ context.Context, _ int, _, _ string, _ bot.Options, _ ...telegram.StartOption) (*bot.Bot, error) {
		return bot.New(1, "0123456789abcdef0123456789abcdef", "123456:fake-test-token", bot.Options{})
	}
	gotd, err := startSession(context.Background(), 1, "0123456789abcdef0123456789abcdef", "123456:fake-test-token", t.TempDir())
	if err != nil || gotd == nil {
		t.Fatalf("gotd adapter not constructed: %v", err)
	}
}
