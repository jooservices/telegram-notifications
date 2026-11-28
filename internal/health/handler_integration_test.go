//go:build integration

package health

import (
	"context"
	"net/http"
	"os"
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
