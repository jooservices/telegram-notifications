package telegram

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jooservices/telegram-notifications/internal/dispatch"
	"github.com/jooservices/telegram-notifications/internal/registry"
)

func testClaim(t *testing.T, box *registry.AESBox) dispatch.Claim {
	t.Helper()
	sealed, err := box.Seal("123:token")
	if err != nil {
		t.Fatal(err)
	}
	return dispatch.Claim{ID: "receipt", ChatID: "-100123", Text: "hello world", BotSecret: sealed}
}

func TestSendUsesRegisteredCredentialAndRequiresMessageReceipt(t *testing.T) {
	box := registry.NewAESBox([32]byte{1})
	claim := testClaim(t, box)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/bot123:token/sendMessage" || r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
			t.Errorf("unexpected Telegram request: %s %s", r.Method, r.URL.Path)
		}
		if err := r.ParseForm(); err != nil || r.Form.Get("chat_id") != claim.ChatID || r.Form.Get("text") != claim.Text {
			t.Errorf("bad Telegram payload: %v %v", r.Form, err)
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":42}}`))
	}))
	defer server.Close()
	if messageID, err := New(server.URL, box).Send(context.Background(), claim); err != nil || messageID != 42 {
		t.Fatalf("message receipt: id=%d err=%v", messageID, err)
	}
	for _, response := range []struct {
		code int
		body string
	}{
		{http.StatusOK, `{"ok":false}`},
		{http.StatusOK, `{"ok":true,"result":{}}`},
		{http.StatusTooManyRequests, `{"ok":false}`},
		{http.StatusForbidden, `{"ok":false}`},
		{http.StatusOK, "invalid-json"},
	} {
		failure := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(response.code)
			_, _ = w.Write([]byte(response.body))
		}))
		messageID, err := New(failure.URL, box).Send(context.Background(), claim)
		if err == nil || messageID != 0 {
			t.Fatal("unproven Telegram success accepted")
		}
		if definite := response.body == `{"ok":false}` && response.code != http.StatusTooManyRequests; errors.Is(err, dispatch.ErrDefiniteFailure) != definite {
			t.Fatalf("wrong rejection classification: status=%d body=%s error=%v", response.code, response.body, err)
		}
		if response.code == http.StatusTooManyRequests {
			var limited dispatch.RateLimitError
			if !errors.As(err, &limited) || limited.Delay != time.Second {
				t.Fatalf("429 did not use safe delay: %v", err)
			}
		}
		failure.Close()
	}
}

func TestSendUsesTelegramRetryAfter(t *testing.T) {
	box := registry.NewAESBox([32]byte{1})
	claim := testClaim(t, box)
	for _, tc := range []struct {
		body string
		want time.Duration
	}{
		{`{"parameters":{"retry_after":3}}`, 3 * time.Second},
		{`{"parameters":{"retry_after":99999}}`, 99999 * time.Second},
		{`{"parameters":{"retry_after":999999999999}}`, time.Duration(math.MaxInt64/int64(time.Second)) * time.Second},
		{`bad json`, time.Second},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(tc.body))
		}))
		var limited dispatch.RateLimitError
		messageID, err := New(server.URL, box).Send(context.Background(), claim)
		server.Close()
		if messageID != 0 || !errors.As(err, &limited) || limited.Delay != tc.want {
			t.Fatalf("429 delay = %v, want %v", err, tc.want)
		}
	}
}

func TestSendPreservesUnknownOutcomesAndSealedToken(t *testing.T) {
	box := registry.NewAESBox([32]byte{1})
	claim := testClaim(t, box)
	claim.BotSecret = []byte("invalid ciphertext")
	if _, err := New("https://api.telegram.org", box).Send(context.Background(), claim); !errors.Is(err, dispatch.ErrDefiniteFailure) || strings.Contains(err.Error(), "token") {
		t.Fatalf("credential failure leaked secret: %v", err)
	}
	claim = testClaim(t, box)
	if _, err := New("://invalid", box).Send(context.Background(), claim); err == nil {
		t.Fatal("invalid endpoint accepted")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	server.Close()
	if _, err := New(server.URL, box).Send(context.Background(), claim); err == nil {
		t.Fatal("network failure marked delivered")
	}
}
