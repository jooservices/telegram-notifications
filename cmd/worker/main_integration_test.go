//go:build integration

package main

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	registrydb "github.com/jooservices/telegram-notifications/internal/registry/postgres"
)

func TestOneShotWorkerExitsOnEmptyIsolatedQueue(t *testing.T) {
	dsn := os.Getenv("JOOTN_TEST_DATABASE_URL")
	if dsn == "" {
		t.Fatal("JOOTN_TEST_DATABASE_URL is required")
	}
	admin, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := fmt.Sprintf("jootn_worker_%d", time.Now().UnixNano())
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err := admin.Exec(context.Background(), "CREATE SCHEMA "+quoted); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = admin.Exec(context.Background(), "DROP SCHEMA "+quoted+" CASCADE") }()
	isolatedURL := dsn + "&options=-csearch_path%3D" + schema
	pool, err := pgxpool.New(context.Background(), isolatedURL)
	if err != nil {
		t.Fatal(err)
	}
	if err := registrydb.New(pool).Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	pool.Close()
	workerTestConfig(t, isolatedURL)
	if err := run(context.Background()); err != nil {
		t.Fatalf("empty worker queue: %v", err)
	}
	main()
}
