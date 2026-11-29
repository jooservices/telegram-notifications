//go:build integration

package main

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	registrydb "github.com/jooservices/telegram-notifications/internal/registry/postgres"
)

func TestRetentionCommandUsesOnlyItsConfiguredSchema(t *testing.T) {
	dsn := os.Getenv("JOOTN_TEST_DATABASE_URL")
	if dsn == "" {
		t.Fatal("JOOTN_TEST_DATABASE_URL is required")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := fmt.Sprintf("jootn_retention_command_%d", time.Now().UnixNano())
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+quoted); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = admin.Exec(ctx, "DROP SCHEMA "+quoted+" CASCADE") }()
	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	query.Set("search_path", schema)
	parsed.RawQuery = query.Encode()
	isolatedURL := parsed.String()
	t.Setenv("DATABASE_URL", isolatedURL)
	if err := run(ctx); err == nil {
		t.Fatal("cleanup accepted missing schema")
	}
	pool, err := pgxpool.New(ctx, isolatedURL)
	if err != nil {
		t.Fatal(err)
	}
	if err := registrydb.New(pool).Migrate(ctx); err != nil {
		pool.Close()
		t.Fatal(err)
	}
	pool.Close()
	if err := run(ctx); err != nil {
		t.Fatalf("cleanup failed after migration: %v", err)
	}
}
