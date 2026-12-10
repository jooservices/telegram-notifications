package main

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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

// sentryIngest is a stand-in for Sentry: it records the body of every event it receives.
func sentryIngest(t *testing.T) chan string {
	t.Helper()
	received := make(chan string, 8)
	ingest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		received <- string(body)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(ingest.Close)
	t.Setenv("TELEGRAM_NOTIFICATIONS_SENTRY_DSN", "http://public@"+strings.TrimPrefix(ingest.URL, "http://")+"/1")
	return received
}

func nextEvent(t *testing.T, received chan string) string {
	t.Helper()
	select {
	case body := <-received:
		return body
	case <-time.After(5 * time.Second):
		t.Fatal("no event reached Sentry")
		return ""
	}
}

func TestAFailedWorkerRunReachesSentryWithItsComponentAndRelease_AC1(t *testing.T) {
	workerTestConfig(t, "postgres://test:test@127.0.0.1:1/testdb?sslmode=disable")
	received := sentryIngest(t)
	problem := errors.New("test-only constructor failure")
	previous := newMTProtoClient
	newMTProtoClient = func(int, string, string, *registry.AESBox) (*mtproto.Client, error) { return nil, problem }
	defer func() { newMTProtoClient = previous }()
	if err := run(context.Background()); !errors.Is(err, problem) {
		t.Fatalf("run did not fail as arranged: %v", err)
	}
	body := nextEvent(t, received)
	if !strings.Contains(body, `"component":"worker"`) || !strings.Contains(body, "test-only constructor failure") || !strings.Contains(body, `"release"`) {
		t.Fatalf("event lacks its component, cause or release: %s", body)
	}
}

func TestAWorkerPanicIsReportedWithoutItsValueAndStillStopsTheProcess_AC1_AC2(t *testing.T) {
	workerTestConfig(t, "postgres://test:test@127.0.0.1:1/testdb?sslmode=disable")
	received := sentryIngest(t)
	previous := newMTProtoClient
	newMTProtoClient = func(int, string, string, *registry.AESBox) (*mtproto.Client, error) {
		panic("sending the text: the owner's private message")
	}
	defer func() { newMTProtoClient = previous }()
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("the panic must continue after it was reported")
			}
		}()
		_ = run(context.Background())
	}()
	body := nextEvent(t, received)
	if !strings.Contains(body, `"component":"worker"`) || !strings.Contains(body, "panic with a value of type string") {
		t.Fatalf("panic event lacks its component or description: %s", body)
	}
	if strings.Contains(body, "private message") {
		t.Fatalf("the panic value reached Sentry: %s", body)
	}
}
