package main

import (
	"context"
	"strings"
	"testing"
)

func TestRunRequiresDatabaseURL(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	if err := run(context.Background()); err == nil {
		t.Fatal("cleanup started without database")
	}
	t.Setenv("DATABASE_URL", "://invalid")
	if err := run(context.Background()); err == nil {
		t.Fatal("invalid database URL accepted")
	}
}

func TestRunRefusesToStartWithoutSentryWhenItIsRequired_AC3(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://test:test@127.0.0.1:5432/testdb?sslmode=disable")
	t.Setenv("REQUIRE_SENTRY", "true")
	t.Setenv("TELEGRAM_NOTIFICATIONS_SENTRY_DSN", "")
	if err := run(context.Background()); err == nil || !strings.Contains(err.Error(), "REQUIRE_SENTRY") {
		t.Fatalf("retention started without error reporting although it is required: %v", err)
	}
}
