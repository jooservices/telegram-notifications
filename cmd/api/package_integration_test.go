//go:build integration

package main

import (
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestPackagedAPIStopsCleanlyOnSIGTERM_AC3(t *testing.T) {
	dsn := os.Getenv("JOOTN_TEST_DATABASE_URL")
	if dsn == "" {
		t.Fatal("JOOTN_TEST_DATABASE_URL is required")
	}
	reserved, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := reserved.Addr().String()
	_ = reserved.Close()
	binary, err := filepath.Abs(filepath.Join("..", "..", "bin", "telegram-notifications-api"))
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(binary)
	command.Env = append(os.Environ(),
		"DATABASE_URL="+dsn, "HTTP_ADDR="+address,
		"OPERATOR_API_KEY="+strings.Repeat("a", 32),
		"REGISTRY_ENCRYPTION_KEY="+base64.StdEncoding.EncodeToString([]byte(strings.Repeat("0", 32))),
	)
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if command.ProcessState == nil {
			_ = command.Process.Kill()
			_ = command.Wait()
		}
	}()
	client := &http.Client{Timeout: 500 * time.Millisecond}
	endpoint := fmt.Sprintf("http://%s/health/ready", address)
	deadline := time.Now().Add(5 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		response, err := client.Get(endpoint)
		if err == nil {
			_ = response.Body.Close()
			if response.StatusCode == http.StatusOK {
				ready = true
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		t.Fatal("packaged API did not become ready")
	}
	if err := command.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	stopped := make(chan error, 1)
	go func() { stopped <- command.Wait() }()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatalf("API did not exit cleanly: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("API did not stop within five seconds")
	}
	if response, err := client.Get(endpoint); err == nil {
		_ = response.Body.Close()
		t.Fatal("API still accepted HTTP after SIGTERM")
	}
}
