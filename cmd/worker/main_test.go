package main

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/jooservices/telegram-notifications/internal/dispatch/mtproto"
	"github.com/jooservices/telegram-notifications/internal/registry"
)

func workerTestConfig(t *testing.T, dsn string) {
	t.Helper()
	t.Setenv("DATABASE_URL", dsn)
	t.Setenv("OPERATOR_API_KEY", "test-only-operator-key-with-32-characters")
	t.Setenv("REGISTRY_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	t.Setenv("MTPROTO_APP_ID", "12345")
	t.Setenv("MTPROTO_APP_HASH", "0123456789abcdef0123456789abcdef")
	t.Setenv("MTPROTO_SESSION_DIR", t.TempDir())
	t.Setenv("MTPROTO_SESSION_INSTANCE", "test")
}

func TestRunRejectsInvalidSettingsWithoutLeakingCredentials(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	if err := run(context.Background()); err == nil {
		t.Fatal("missing database accepted")
	}
	workerTestConfig(t, "postgres://secret:secret@localhost/testdb?pool_max_conns=invalid")
	if err := run(context.Background()); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("unsafe pool configuration error: %v", err)
	}
	workerTestConfig(t, "postgres://secret:secret@127.0.0.1:1/testdb?sslmode=disable&connect_timeout=1")
	if err := run(context.Background()); err == nil {
		t.Fatal("unavailable PostgreSQL accepted")
	}
}

func TestRunFailsClosedWithoutMTProtoSettings(t *testing.T) {
	workerTestConfig(t, "postgres://test:test@127.0.0.1:1/testdb?sslmode=disable")
	t.Setenv("MTPROTO_APP_ID", "")
	if err := run(context.Background()); err == nil || !strings.Contains(err.Error(), "MTPROTO_APP_ID") {
		t.Fatalf("worker accepted missing MTProto configuration: %v", err)
	}
}

func TestRunPropagatesMTProtoConstructionFailure(t *testing.T) {
	workerTestConfig(t, "postgres://test:test@127.0.0.1:1/testdb?sslmode=disable")
	problem := errors.New("test-only constructor failure")
	previous := newMTProtoClient
	newMTProtoClient = func(int, string, string, *registry.AESBox) (*mtproto.Client, error) {
		return nil, problem
	}
	defer func() { newMTProtoClient = previous }()
	if err := run(context.Background()); !errors.Is(err, problem) {
		t.Fatalf("worker hid MTProto startup error: %v", err)
	}
}

func TestRunRefusesToStartWithoutSentryWhenItIsRequired_AC3(t *testing.T) {
	workerTestConfig(t, "postgres://test:test@127.0.0.1:5432/testdb?sslmode=disable")
	t.Setenv("REQUIRE_SENTRY", "true")
	t.Setenv("TELEGRAM_NOTIFICATIONS_SENTRY_DSN", "")
	if err := run(context.Background()); err == nil || !strings.Contains(err.Error(), "REQUIRE_SENTRY") {
		t.Fatalf("worker started without error reporting although it is required: %v", err)
	}
}
