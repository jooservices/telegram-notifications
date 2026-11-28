//go:build integration

package health

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresReadinessChangesWhenPoolIsUnavailable_AC2(t *testing.T) {
	dsn := os.Getenv("JOOTN_TEST_DATABASE_URL")
	if dsn == "" {
		t.Fatal("JOOTN_TEST_DATABASE_URL is required for integration tests")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal("create isolated PostgreSQL pool:", err)
	}
	defer pool.Close()
	mux := http.NewServeMux()
	Register(mux, pool, time.Second)
	if got := request(t, mux, "/health/ready").Code; got != http.StatusOK {
		t.Fatalf("readiness with PostgreSQL = %d", got)
	}
	pool.Close()
	if got := request(t, mux, "/health/ready").Code; got != http.StatusServiceUnavailable {
		t.Fatalf("readiness after dependency closes = %d", got)
	}
	if got := request(t, mux, "/health/live").Code; got != http.StatusOK {
		t.Fatalf("liveness after dependency closes = %d", got)
	}
}

func TestReadinessTracksPostgresNetworkOutageAndRecovery_AC1_AC2(t *testing.T) {
	dsn := os.Getenv("JOOTN_TEST_DATABASE_URL")
	if dsn == "" {
		t.Fatal("JOOTN_TEST_DATABASE_URL is required for integration tests")
	}
	settings, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal("parse isolated PostgreSQL URL:", err)
	}
	var available atomic.Bool
	available.Store(true)
	dialer := &net.Dialer{}
	settings.ConnConfig.DialFunc = func(ctx context.Context, network, address string) (net.Conn, error) {
		if !available.Load() {
			return nil, errors.New("dependency connection unavailable")
		}
		return dialer.DialContext(ctx, network, address)
	}
	pool, err := pgxpool.NewWithConfig(context.Background(), settings)
	if err != nil {
		t.Fatal("create isolated PostgreSQL pool:", err)
	}
	defer pool.Close()
	mux := http.NewServeMux()
	Register(mux, pool, time.Second)
	if got := request(t, mux, "/health/ready").Code; got != http.StatusOK {
		t.Fatalf("readiness before outage = %d", got)
	}
	available.Store(false)
	pool.Reset() // Drop idle connections so the next probe must dial the dependency.
	if got := request(t, mux, "/health/ready").Code; got != http.StatusServiceUnavailable {
		t.Fatalf("readiness during outage = %d", got)
	}
	if got := request(t, mux, "/health/live").Code; got != http.StatusOK {
		t.Fatalf("liveness during outage = %d", got)
	}
	available.Store(true)
	if got := request(t, mux, "/health/ready").Code; got != http.StatusOK {
		t.Fatalf("readiness after recovery = %d", got)
	}
}
