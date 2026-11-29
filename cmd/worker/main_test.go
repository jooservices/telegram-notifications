package main

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"
)

func workerTestConfig(t *testing.T, dsn string) {
	t.Helper()
	t.Setenv("DATABASE_URL", dsn)
	t.Setenv("OPERATOR_API_KEY", "test-only-operator-key-with-32-characters")
	t.Setenv("REGISTRY_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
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
