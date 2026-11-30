//go:build integration

package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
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

func TestTwoPackagedWorkerLoopsUseOneIsolatedQueue_AC1_AC3(t *testing.T) {
	dsn := os.Getenv("JOOTN_TEST_DATABASE_URL")
	if dsn == "" {
		t.Fatal("JOOTN_TEST_DATABASE_URL is required")
	}
	admin, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := fmt.Sprintf("jootn_worker_loop_%d", time.Now().UnixNano())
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
	binary := filepath.Join(t.TempDir(), "worker")
	build := exec.Command("go", "build", "-o", binary, ".")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build worker: %v %s", err, output)
	}
	var processes []*exec.Cmd
	var logs []*bytes.Buffer
	defer func() {
		for _, command := range processes {
			if command.ProcessState == nil {
				_ = syscall.Kill(-command.Process.Pid, syscall.SIGTERM)
				_ = command.Wait()
			}
		}
	}()
	for i := 0; i < 2; i++ {
		command := exec.Command("../../deploy/systemd/run-worker-loop.sh", binary)
		command.Env = append(os.Environ(), "WORKER_POLL_SECONDS=1")
		command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		output := &bytes.Buffer{}
		command.Stdout, command.Stderr = io.Discard, output
		if err := command.Start(); err != nil {
			t.Fatal(err)
		}
		processes = append(processes, command)
		logs = append(logs, output)
	}
	time.Sleep(2300 * time.Millisecond)
	for _, command := range processes {
		if err := syscall.Kill(-command.Process.Pid, syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
	}
	for i, command := range processes {
		if err := command.Wait(); err != nil {
			t.Fatalf("loop %d exited incorrectly: %v %s", i, err, logs[i].String())
		}
		if count := strings.Count(logs[i].String(), "processed 0 notification"); count < 2 {
			t.Fatalf("loop %d did not poll twice: count=%d output=%s", i, count, logs[i].String())
		}
	}
}
