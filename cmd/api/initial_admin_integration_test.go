//go:build integration

package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	registrydb "github.com/jooservices/telegram-notifications/internal/registry/postgres"
)

func TestStartupCreatesTheFirstAccountOnlyOnce(t *testing.T) {
	dsn := os.Getenv("JOOTN_TEST_DATABASE_URL")
	if dsn == "" {
		t.Fatal("JOOTN_TEST_DATABASE_URL is required")
	}
	admin, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := fmt.Sprintf("jootn_main_%d", time.Now().UnixNano())
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err := admin.Exec(context.Background(), "CREATE SCHEMA "+quoted); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = admin.Exec(context.Background(), "DROP SCHEMA "+quoted+" CASCADE") }()
	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	query.Set("search_path", schema)
	parsed.RawQuery = query.Encode()
	pool, err := pgxpool.New(context.Background(), parsed.String())
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := registrydb.New(pool).Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DATABASE_URL", parsed.String())
	reserved, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := reserved.Addr().String()
	_ = reserved.Close()
	t.Setenv("HTTP_ADDR", address)
	t.Setenv("OPERATOR_API_KEY", "test-only-operator-key-with-32-characters")
	t.Setenv("REGISTRY_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	t.Setenv("INITIAL_ADMIN_USERNAME", "admin")
	t.Setenv("INITIAL_ADMIN_PASSWORD", "a long enough password")
	start := func() (stop func() error) {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- run(ctx) }()
		return func() error { cancel(); return <-done }
	}
	stop := start()
	deadline := time.Now().Add(15 * time.Second)
	for {
		var accounts int
		if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM console_users`).Scan(&accounts); err != nil {
			t.Fatal(err)
		}
		if accounts == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the first account was not created")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := stop(); err != nil {
		t.Fatalf("first startup: %v", err)
	}
	stop = start()
	waitUntilLive(t, address)
	if err := stop(); err != nil {
		t.Fatalf("second startup: %v", err)
	}
	var count int
	var hash string
	if err := pool.QueryRow(context.Background(), `SELECT count(*),max(password_hash) FROM console_users`).Scan(&count, &hash); err != nil || count != 1 || hash == "a long enough password" {
		t.Fatalf("accounts after two starts: %d %v", count, err)
	}
	t.Setenv("INITIAL_ADMIN_PASSWORD", "short")
	if _, err := pool.Exec(context.Background(), `DELETE FROM console_users`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := run(ctx); err == nil {
		t.Fatal("a weak initial password was accepted")
	}
}

// waitUntilLive returns once the API answers, so the test stops a process that has really finished starting.
func waitUntilLive(t *testing.T, address string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if response, err := http.Get("http://" + address + "/health/live"); err == nil {
			_ = response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the API did not become live")
}
