package main

import (
	"context"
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
