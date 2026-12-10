package main

import (
	"context"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func setValidConfig(t *testing.T) {
	t.Helper()
	t.Setenv("DATABASE_URL", "postgres://test:test@127.0.0.1:5432/testdb?sslmode=disable")
	t.Setenv("HTTP_ADDR", "127.0.0.1:0")
	t.Setenv("READY_TIMEOUT", "1s")
	t.Setenv("OPERATOR_API_KEY", "test-only-operator-key-with-32-characters")
	t.Setenv("REGISTRY_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
}

func TestRunRejectsMissingConfig(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("HTTP_ADDR", "127.0.0.1:0")
	if err := run(context.Background()); err == nil {
		t.Fatal("run accepted missing DATABASE_URL")
	}
}

func TestRunRejectsInvalidPoolSettingsWithoutCredentials(t *testing.T) {
	setValidConfig(t)
	t.Setenv("DATABASE_URL", "postgres://secret:secret@localhost/testdb?pool_max_conns=invalid")
	err := run(context.Background())
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("unsafe pool error: %v", err)
	}
}

func TestRunRejectsOccupiedAddress(t *testing.T) {
	setValidConfig(t)
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = occupied.Close() }()
	t.Setenv("HTTP_ADDR", occupied.Addr().String())
	if err := run(context.Background()); err == nil || err.Error() != "cannot bind HTTP_ADDR" {
		t.Fatalf("unexpected bind result: %v", err)
	}
}

func TestRunStartsAndStops_AC1(t *testing.T) {
	setValidConfig(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := run(ctx); err != nil {
		t.Fatalf("graceful shutdown: %v", err)
	}
}

func TestServeReportsClosedListener(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if err := serve(context.Background(), &http.Server{}, listener, time.Second); err == nil {
		t.Fatal("closed listener was accepted")
	}
}

func TestServeTreatsServerCloseAsClean(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{}
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	if err := serve(context.Background(), server, listener, time.Second); err != nil {
		t.Fatalf("closed server: %v", err)
	}
}

func TestRunReportsInitialAccountFailure(t *testing.T) {
	setValidConfig(t)
	t.Setenv("DATABASE_URL", "postgres://test:test@127.0.0.1:1/testdb?sslmode=disable&connect_timeout=1")
	t.Setenv("INITIAL_ADMIN_USERNAME", "admin")
	t.Setenv("INITIAL_ADMIN_PASSWORD", "a long enough password")
	if err := run(context.Background()); err == nil {
		t.Fatal("run ignored an unreachable database while seeding the first account")
	}
}

func TestRunRefusesToStartWithoutSentryWhenItIsRequired_AC3(t *testing.T) {
	setValidConfig(t)
	t.Setenv("REQUIRE_SENTRY", "true")
	t.Setenv("TELEGRAM_NOTIFICATIONS_SENTRY_DSN", "")
	if err := run(context.Background()); err == nil || !strings.Contains(err.Error(), "REQUIRE_SENTRY") {
		t.Fatalf("api started without error reporting although it is required: %v", err)
	}
}

func TestTheErrorThatEndsTheProcessReachesSentryWithItsComponent_AC1(t *testing.T) {
	setValidConfig(t)
	received := make(chan string, 4)
	ingest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		received <- string(body)
		w.WriteHeader(http.StatusOK)
	}))
	defer ingest.Close()
	host := strings.TrimPrefix(ingest.URL, "http://")
	t.Setenv("TELEGRAM_NOTIFICATIONS_SENTRY_DSN", "http://public@"+host+"/1")
	t.Setenv("OPERATOR_API_KEY", "short")
	if err := run(context.Background()); err == nil {
		t.Fatal("a short operator key was accepted")
	}
	select {
	case body := <-received:
		if !strings.Contains(body, `"component":"api"`) || !strings.Contains(body, "OPERATOR_API_KEY must be at least 32 characters") {
			t.Fatalf("event without its component or cause: %s", body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the error that ended the process never reached Sentry")
	}
}
