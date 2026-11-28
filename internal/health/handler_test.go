package health

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type probeFunc func(context.Context) error

func (fn probeFunc) Ping(ctx context.Context) error { return fn(ctx) }

func request(t *testing.T, handler http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
	return recorder
}

func TestLiveDoesNotDependOnDatabase(t *testing.T) {
	mux := http.NewServeMux()
	calls := 0
	Register(mux, probeFunc(func(context.Context) error { calls++; return errors.New("secret unavailable") }), time.Second)
	response := request(t, mux, "/health/live")
	if response.Code != http.StatusOK || response.Body.String() != "{\"status\":\"live\"}\n" || calls != 0 {
		t.Fatalf("live response = %d %q; calls = %d", response.Code, response.Body.String(), calls)
	}
}

func TestReadyChecksCurrentDependencyState(t *testing.T) {
	mux := http.NewServeMux()
	failed := false
	Register(mux, probeFunc(func(context.Context) error {
		if failed {
			return errors.New("secret database error")
		}
		return nil
	}), time.Second)

	ready := request(t, mux, "/health/ready")
	if ready.Code != http.StatusOK || ready.Body.String() != "{\"status\":\"ready\"}\n" {
		t.Fatalf("ready response = %d %q", ready.Code, ready.Body.String())
	}
	failed = true
	unavailable := request(t, mux, "/health/ready")
	if unavailable.Code != http.StatusServiceUnavailable || unavailable.Body.String() != "{\"status\":\"unavailable\"}\n" || strings.Contains(unavailable.Body.String(), "secret") {
		t.Fatalf("failure response = %d %q", unavailable.Code, unavailable.Body.String())
	}
	if unavailable.Header().Get("Cache-Control") != "no-store" || unavailable.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("unexpected headers: %v", unavailable.Header())
	}
}

func TestReadyTimesOutAndNextRequestDoesNotReuseResult(t *testing.T) {
	mux := http.NewServeMux()
	calls := 0
	Register(mux, probeFunc(func(ctx context.Context) error {
		calls++
		if calls == 1 {
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}), time.Millisecond)
	first := request(t, mux, "/health/ready")
	second := request(t, mux, "/health/ready")
	if first.Code != http.StatusServiceUnavailable || second.Code != http.StatusOK || calls != 2 {
		t.Fatalf("independent probes: first=%d second=%d calls=%d", first.Code, second.Code, calls)
	}
}
