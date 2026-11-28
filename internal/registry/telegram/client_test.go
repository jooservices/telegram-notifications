package telegram

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jooservices/telegram-notifications/internal/registry"
)

func TestTelegramValidatesBotAndChannelPermission(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			_, _ = fmt.Fprint(w, `{"ok":true,"result":{"id":123,"is_bot":true,"username":"notifier"}}`)
		case strings.HasSuffix(r.URL.Path, "/getChat"):
			_, _ = fmt.Fprint(w, `{"ok":true,"result":{"id":-100123,"type":"channel"}}`)
		case strings.HasSuffix(r.URL.Path, "/getChatMember"):
			_, _ = fmt.Fprint(w, `{"ok":true,"result":{"status":"administrator","can_post_messages":true}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := New(server.URL)
	bot, err := client.ValidateBot(context.Background(), "secret-token")
	if err != nil || bot.TelegramID != 123 {
		t.Fatalf("valid bot rejected: %+v %v", bot, err)
	}
	chat, err := client.ValidateDestination(context.Background(), "secret-token", "@channel", bot.TelegramID)
	if err != nil || chat.ChatID != "-100123" || chat.Type != "channel" {
		t.Fatalf("valid channel rejected: %+v %v", chat, err)
	}
}

func TestTelegramRejectsUnsafeOrUnavailableResponses(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		body     string
		wantDown bool
	}{
		{"rejected", http.StatusUnauthorized, `{"ok":false}`, false},
		{"server unavailable", http.StatusBadGateway, `{"ok":false}`, true},
		{"rate limited", http.StatusTooManyRequests, `{"ok":false}`, true},
		{"malformed", http.StatusOK, `{`, true},
		{"ok false", http.StatusOK, `{"ok":false}`, false},
		{"not a bot", http.StatusOK, `{"ok":true,"result":{"id":123,"is_bot":false}}`, false},
		{"invalid result", http.StatusOK, `{"ok":true,"result":"wrong"}`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			_, err := New(server.URL).ValidateBot(context.Background(), "secret-token")
			if err == nil || strings.Contains(err.Error(), "secret-token") {
				t.Fatalf("unsafe bot validation error: %v", err)
			}
			if tc.wantDown != errors.Is(err, registry.ErrValidationUnavailable) {
				t.Fatalf("unexpected availability classification: %v", err)
			}
		})
	}
	if _, err := New("://invalid").ValidateBot(context.Background(), "secret-token"); !errors.Is(err, registry.ErrValidationUnavailable) {
		t.Fatalf("invalid endpoint leaked: %v", err)
	}
	var result any
	if err := New("://invalid").call(context.Background(), "secret-token", "getMe", make(chan int), &result); !errors.Is(err, registry.ErrValidationUnavailable) {
		t.Fatalf("marshal failure leaked: %v", err)
	}
	closed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	endpoint := closed.URL
	closed.Close()
	if _, err := New(endpoint).ValidateBot(context.Background(), "secret-token"); !errors.Is(err, registry.ErrValidationUnavailable) {
		t.Fatalf("transport failure misclassified: %v", err)
	}
}

func TestTelegramChecksChatTypeAndMembership(t *testing.T) {
	for _, tc := range []struct {
		name, chatType, member string
		canPost, canSend       bool
	}{
		{"channel member", "channel", "member", false, false},
		{"channel admin without post", "channel", "administrator", false, false},
		{"group left", "group", "left", false, false},
		{"restricted group", "supergroup", "restricted", false, false},
		{"unknown type", "secret", "administrator", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/getChat") {
					_, _ = fmt.Fprintf(w, `{"ok":true,"result":{"id":-100123,"type":%q}}`, tc.chatType)
					return
				}
				_, _ = fmt.Fprintf(w, `{"ok":true,"result":{"status":%q,"can_post_messages":%t,"can_send_messages":%t}}`, tc.member, tc.canPost, tc.canSend)
			}))
			defer server.Close()
			_, err := New(server.URL).ValidateDestination(context.Background(), "secret-token", "-100123", 123)
			if !errors.Is(err, registry.ErrInvalidDestination) {
				t.Fatalf("unsafe destination was accepted: %v", err)
			}
		})
	}
	if !canSend("private", "restricted", false, true, false, false) || !canSend("group", "member", false, false, false, true) || !canSend("channel", "creator", false, false, false, false) || validChatType("unknown") {
		t.Fatal("Telegram permission rules are inconsistent")
	}
}

func TestTelegramChecksGroupDefaultAndRestrictedPermissions(t *testing.T) {
	for _, tc := range []struct {
		name, member                                         string
		defaultAllowed, memberAllowed, isMember, wantAllowed bool
	}{
		{"member allowed by default", "member", true, false, false, true},
		{"member blocked by default", "member", false, false, false, false},
		{"restricted present and allowed", "restricted", false, true, true, true},
		{"restricted absent", "restricted", true, true, false, false},
		{"restricted cannot send", "restricted", true, false, true, false},
		{"administrator overrides default", "administrator", false, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/getChat") {
					_, _ = fmt.Fprintf(w, `{"ok":true,"result":{"id":-100123,"type":"supergroup","permissions":{"can_send_messages":%t}}}`, tc.defaultAllowed)
					return
				}
				_, _ = fmt.Fprintf(w, `{"ok":true,"result":{"status":%q,"can_send_messages":%t,"is_member":%t}}`, tc.member, tc.memberAllowed, tc.isMember)
			}))
			defer server.Close()
			_, err := New(server.URL).ValidateDestination(context.Background(), "secret-token", "-100123", 123)
			if tc.wantAllowed != (err == nil) {
				t.Fatalf("group permission accepted=%t, want=%t: %v", err == nil, tc.wantAllowed, err)
			}
		})
	}
}

func TestTelegramRejectsFailedChatAndMembershipChecks(t *testing.T) {
	for _, rejectMethod := range []string{"getChat", "getChatMember"} {
		t.Run(rejectMethod, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/"+rejectMethod) {
					w.WriteHeader(http.StatusForbidden)
					_, _ = fmt.Fprint(w, `{"ok":false}`)
					return
				}
				_, _ = fmt.Fprint(w, `{"ok":true,"result":{"id":-100123,"type":"channel"}}`)
			}))
			defer server.Close()
			_, err := New(server.URL).ValidateDestination(context.Background(), "secret-token", "-100123", 123)
			if err == nil || strings.Contains(err.Error(), "secret-token") {
				t.Fatalf("failed Telegram validation accepted or leaked: %v", err)
			}
		})
	}
}
