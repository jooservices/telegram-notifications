//go:build integration

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPackagedArtifactsAndRepeatedMigration_AC1_AC2(t *testing.T) {
	source := filepath.Join("..", "..", "bin")
	names := []string{"telegram-notifications-api", "telegram-notifications-migrate", "telegram-notifications-worker", "telegram-notifications-retention"}
	for _, name := range names {
		info, err := os.Stat(filepath.Join(source, name))
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
			t.Fatalf("expected executable artifact %s: %v", name, err)
		}
	}
	dsn := os.Getenv("JOOTN_TEST_DATABASE_URL")
	if dsn == "" {
		t.Fatal("JOOTN_TEST_DATABASE_URL is required")
	}
	admin, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := fmt.Sprintf("jootn_package_%d", time.Now().UnixNano())
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err := admin.Exec(context.Background(), "CREATE SCHEMA "+quoted); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = admin.Exec(context.Background(), "DROP SCHEMA "+quoted+" CASCADE") }()
	isolatedURL := dsn + "&options=-csearch_path%3D" + schema
	temp := t.TempDir()
	binary := filepath.Join(temp, "telegram-notifications-migrate")
	data, err := os.ReadFile(filepath.Join(source, "telegram-notifications-migrate"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binary, data, 0700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		command := exec.Command(binary)
		command.Dir = temp
		command.Env = append(os.Environ(), "DATABASE_URL="+isolatedURL)
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("packaged migration run %d: %v %s", i+1, err, output)
		}
	}
	pool, err := pgxpool.New(context.Background(), isolatedURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var table string
	if err := pool.QueryRow(context.Background(), "SELECT to_regclass('telegram_bots')::text").Scan(&table); err != nil {
		t.Fatal(err)
	}
	if table != "telegram_bots" {
		t.Fatalf("missing migrated schema: %q", table)
	}
}
