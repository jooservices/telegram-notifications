package main

import (
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func setValidConfig(t *testing.T) {
	t.Helper()
	t.Setenv("DATABASE_URL", "postgres://test:test@127.0.0.1:5432/testdb?sslmode=disable")
	t.Setenv("HTTP_ADDR", "127.0.0.1:0")
	t.Setenv("READY_TIMEOUT", "1s")
}

func TestRunRejectsMissingConfig(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("HTTP_ADDR", "127.0.0.1:0")
	if err := run(context.Background()); err == nil {
		t.Fatal("run accepted missing DATABASE_URL")
	}
}

func TestRunRejectsInvalidPoolSettingsWithoutCredentials(t *testing.T) {
	setValidConfig(t)
	t.Setenv("DATABASE_URL", "postgres://secret:secret@localhost/testdb?pool_max_conns=invalid")
	err := run(context.Background())
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("unsafe pool error: %v", err)
	}
}

func TestRunRejectsOccupiedAddress(t *testing.T) {
	setValidConfig(t)
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	t.Setenv("HTTP_ADDR", occupied.Addr().String())
	if err := run(context.Background()); err == nil || err.Error() != "cannot bind HTTP_ADDR" {
		t.Fatalf("unexpected bind result: %v", err)
	}
}

func TestRunStopsOnCancelledContext(t *testing.T) {
	setValidConfig(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := run(ctx); err != nil {
		t.Fatalf("graceful shutdown: %v", err)
	}
}

func TestServeReportsClosedListener(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listener.Close()
	if err := serve(context.Background(), &http.Server{}, listener, time.Second); err == nil {
		t.Fatal("closed listener was accepted")
	}
}

func TestServeTreatsServerCloseAsClean(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{}
	server.Close()
	if err := serve(context.Background(), server, listener, time.Second); err != nil {
		t.Fatalf("closed server: %v", err)
	}
}
