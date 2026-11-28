package main

import (
	"context"
	"strings"
	"testing"
)

func TestRunRejectsInvalidSettingsWithoutCredentials(t *testing.T) {
	err := run(context.Background(), "postgres://secret:secret@localhost:badport/testdb")
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("unsafe configuration error: %v", err)
	}
}

func TestRunReportsUnavailableTestDatabaseSafely(t *testing.T) {
	err := run(context.Background(), "postgres://secret:secret@127.0.0.1:1/testdb?sslmode=disable&connect_timeout=1")
	if err == nil || err.Error() != "registry migration failed" {
		t.Fatalf("unsafe migration failure: %v", err)
	}
}
