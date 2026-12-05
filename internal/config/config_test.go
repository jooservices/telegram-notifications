package config

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

func TestLoadDefaultsAndOverrides(t *testing.T) {
	t.Setenv("OPERATOR_API_KEY", "test-only-operator-key-with-32-characters")
	t.Setenv("REGISTRY_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/testdb?sslmode=disable")
	t.Setenv("HTTP_ADDR", "")
	t.Setenv("READY_TIMEOUT", "")
	t.Setenv("MAX_PENDING_NOTIFICATIONS", "")
	t.Setenv("BOT_MIN_INTERVAL", "")
	t.Setenv("DESTINATION_MIN_INTERVAL", "")
	t.Setenv("MAX_SEND_ATTEMPTS", "")
	settings, err := Load()
	if err != nil || settings.ListenAddress != "127.0.0.1:8080" || settings.ReadyTimeout != 2*time.Second || settings.MaxPending != 10000 || settings.BotMinInterval != time.Second || settings.DestinationMinInterval != 2*time.Second || settings.MaxSendAttempts != 5 {
		t.Fatalf("default config = %+v, %v", settings, err)
	}
	t.Setenv("HTTP_ADDR", "127.0.0.1:9000")
	t.Setenv("READY_TIMEOUT", "750ms")
	t.Setenv("MAX_PENDING_NOTIFICATIONS", "100")
	t.Setenv("BOT_MIN_INTERVAL", "200ms")
	t.Setenv("DESTINATION_MIN_INTERVAL", "300ms")
	t.Setenv("MAX_SEND_ATTEMPTS", "2")
	settings, err = Load()
	if err != nil || settings.ListenAddress != "127.0.0.1:9000" || settings.ReadyTimeout != 750*time.Millisecond || settings.MaxPending != 100 || settings.BotMinInterval != 200*time.Millisecond || settings.DestinationMinInterval != 300*time.Millisecond || settings.MaxSendAttempts != 2 {
		t.Fatalf("overridden config = %+v, %v", settings, err)
	}
}

func TestLoadRejectsInvalidPacingAndRetryBudget(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/testdb")
	t.Setenv("OPERATOR_API_KEY", "test-only-operator-key-with-32-characters")
	t.Setenv("REGISTRY_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	for _, tc := range []struct {
		key    string
		values []string
	}{
		{"BOT_MIN_INTERVAL", []string{"bad", "1ms", "2m"}},
		{"DESTINATION_MIN_INTERVAL", []string{"bad", "1ms", "2m"}},
		{"MAX_SEND_ATTEMPTS", []string{"bad", "0", "21"}},
	} {
		for _, value := range tc.values {
			t.Setenv(tc.key, value)
			if _, err := Load(); err == nil {
				t.Fatalf("%s=%q accepted", tc.key, value)
			}
		}
		t.Setenv(tc.key, "")
	}
}

func TestLoadRejectsInvalidCapacity(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/testdb")
	t.Setenv("OPERATOR_API_KEY", "test-only-operator-key-with-32-characters")
	t.Setenv("REGISTRY_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	for _, raw := range []string{"wrong", "0", "1000001"} {
		t.Setenv("MAX_PENDING_NOTIFICATIONS", raw)
		if _, err := Load(); err == nil {
			t.Fatalf("invalid capacity accepted: %q", raw)
		}
	}
}

func TestLoadRejectsInvalidSettingsWithoutLeakingCredentials(t *testing.T) {
	t.Setenv("OPERATOR_API_KEY", "test-only-operator-key-with-32-characters")
	t.Setenv("REGISTRY_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	cases := []struct {
		name, address, dsn, timeout string
	}{
		{"address", "invalid", "postgres://secret:secret@localhost/test", ""},
		{"missing database", "127.0.0.1:8080", "", ""},
		{"wrong scheme", "127.0.0.1:8080", "http://secret:secret@localhost/test", ""},
		{"invalid timeout", "127.0.0.1:8080", "postgres://secret:secret@localhost/test", "later"},
		{"zero timeout", "127.0.0.1:8080", "postgres://secret:secret@localhost/test", "0s"},
		{"large timeout", "127.0.0.1:8080", "postgres://secret:secret@localhost/test", "11s"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HTTP_ADDR", tc.address)
			t.Setenv("DATABASE_URL", tc.dsn)
			t.Setenv("READY_TIMEOUT", tc.timeout)
			_, err := Load()
			if err == nil || strings.Contains(err.Error(), "secret") {
				t.Fatalf("unsafe config error: %v", err)
			}
		})
	}
}

func TestLoadRejectsMissingOperatorAndEncryptionKeys(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://secret:secret@localhost/testdb")
	t.Setenv("HTTP_ADDR", "127.0.0.1:8080")
	t.Setenv("READY_TIMEOUT", "1s")
	t.Setenv("OPERATOR_API_KEY", "short")
	t.Setenv("REGISTRY_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	if _, err := Load(); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("unsafe operator key error: %v", err)
	}
	t.Setenv("OPERATOR_API_KEY", "test-only-operator-key-with-32-characters")
	for _, key := range []string{"not-base64", "c2hvcnQ="} {
		t.Setenv("REGISTRY_ENCRYPTION_KEY", key)
		if _, err := Load(); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatalf("unsafe encryption key error: %v", err)
		}
	}
}

func TestLoadMTProtoWorker(t *testing.T) {
	t.Setenv("MTPROTO_APP_ID", "12345")
	t.Setenv("MTPROTO_APP_HASH", "0123456789abcdef0123456789abcdef")
	t.Setenv("MTPROTO_SESSION_DIR", "/tmp/jootn-test-session")
	t.Setenv("MTPROTO_SESSION_INSTANCE", "")
	got, err := LoadMTProtoWorker()
	if err != nil || got.AppID != 12345 || got.SessionRoot != "/tmp/jootn-test-session/default" {
		t.Fatalf("valid worker config: %#v %v", got, err)
	}
	t.Setenv("MTPROTO_SESSION_INSTANCE", "worker-2")
	if got, err := LoadMTProtoWorker(); err != nil || got.SessionRoot != "/tmp/jootn-test-session/worker-2" {
		t.Fatalf("instance isolation: %#v %v", got, err)
	}
	for _, tt := range []struct{ key, value string }{
		{"MTPROTO_APP_ID", "0"}, {"MTPROTO_APP_ID", "bad"},
		{"MTPROTO_APP_HASH", "short"}, {"MTPROTO_APP_HASH", strings.Repeat("z", 32)},
		{"MTPROTO_SESSION_DIR", "relative/path"}, {"MTPROTO_SESSION_DIR", "/"},
		{"MTPROTO_SESSION_INSTANCE", "../other"},
	} {
		t.Run(tt.key+"="+tt.value, func(t *testing.T) {
			t.Setenv(tt.key, tt.value)
			if _, err := LoadMTProtoWorker(); err == nil || strings.Contains(err.Error(), "0123456789abcdef") {
				t.Fatalf("invalid worker setting accepted or leaked: %v", err)
			}
		})
	}
}

func TestLoadConsoleAndTelegramSettings(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/testdb")
	t.Setenv("OPERATOR_API_KEY", "test-only-operator-key-with-32-characters")
	t.Setenv("REGISTRY_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	t.Setenv("INITIAL_ADMIN_USERNAME", "")
	t.Setenv("INITIAL_ADMIN_PASSWORD", "")
	t.Setenv("TELEGRAM_API_URL", "")
	settings, err := Load()
	if err != nil || settings.TelegramAPIURL != "https://api.telegram.org" || settings.InitialAdminUsername != "" {
		t.Fatalf("defaults: %+v %v", settings, err)
	}
	t.Setenv("INITIAL_ADMIN_USERNAME", "admin")
	t.Setenv("INITIAL_ADMIN_PASSWORD", "a long enough password")
	t.Setenv("TELEGRAM_API_URL", "http://127.0.0.1:9999")
	settings, err = Load()
	if err != nil || settings.TelegramAPIURL != "http://127.0.0.1:9999" || settings.InitialAdminUsername != "admin" || settings.InitialAdminPassword != "a long enough password" {
		t.Fatalf("overrides: %+v %v", settings, err)
	}
	for _, bad := range []string{"ftp://example.com", "not a url", "https://"} {
		t.Setenv("TELEGRAM_API_URL", bad)
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "TELEGRAM_API_URL") {
			t.Fatalf("telegram url %q accepted: %v", bad, err)
		}
	}
	t.Setenv("TELEGRAM_API_URL", "")
	t.Setenv("INITIAL_ADMIN_PASSWORD", "")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "INITIAL_ADMIN") {
		t.Fatalf("half-set initial account accepted: %v", err)
	}
}
