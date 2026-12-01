package main

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestAC1StatePersistsIdentityAcrossRestart(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "proof")
	created, err := createState(dir, "@test_destination", "test event")
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := loadState(dir, "@test_destination", "test event")
	if err != nil || loaded != created {
		t.Fatalf("identity changed across load: %+v %+v %v", created, loaded, err)
	}
	if _, err := loadState(dir, "@other", "test event"); err == nil {
		t.Fatal("changed peer accepted")
	}
	if _, err := loadState(dir, "@test_destination", "changed text"); err == nil {
		t.Fatal("changed payload accepted")
	}
	info, err := os.Stat(statePath(dir))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("state file mode: %v %v", info, err)
	}
}

func TestAttemptEvidenceContainsNoMessageOrCredentials(t *testing.T) {
	dir := t.TempDir()
	if err := appendAttempt(dir, attemptRecord{RandomID: 42, Outcome: "unknown"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "attempts.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte(`"random_id":42`)) || !bytes.Contains(data, []byte(`"outcome":"unknown"`)) {
		t.Fatalf("missing safe evidence: %s", data)
	}
	for _, forbidden := range []string{"token", "message", "text", "api_hash"} {
		if bytes.Contains(data, []byte(forbidden)) {
			t.Fatalf("evidence contains %q", forbidden)
		}
	}
}

func TestAC2ConcurrentInitializationCreatesOneIdentity(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "proof")
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := createState(dir, "@test_destination", "test event")
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		} else if !os.IsExist(err) {
			t.Fatal(err)
		}
	}
	if success != 1 {
		t.Fatalf("created %d identities", success)
	}
	if _, err := loadState(dir, "@test_destination", "test event"); err != nil {
		t.Fatal(err)
	}
}

func TestWorldReadableStateDirectoryIsRejected(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "public")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := createState(dir, "@test_destination", "test event"); err == nil {
		t.Fatal("public proof directory accepted")
	}
}

func TestLiveSendRequiresExplicitOptIn(t *testing.T) {
	t.Setenv("POC_TARGET", "@test_destination")
	t.Setenv("POC_TEXT", "test event")
	dir := filepath.Join(t.TempDir(), "proof")
	if _, err := createState(dir, "@test_destination", "test event"); err != nil {
		t.Fatal(err)
	}
	if err := run("send", dir, filepath.Join(t.TempDir(), "session"), 0, false, false); err == nil {
		t.Fatal("send ran without --live")
	}
	if _, err := os.Stat(filepath.Join(dir, "attempts.jsonl")); !os.IsNotExist(err) {
		t.Fatal("attempt recorded without opt-in")
	}
}

func TestAC3AppCredentialsRequiredBeforeLiveSend(t *testing.T) {
	t.Setenv("POC_TARGET", "@test_destination")
	t.Setenv("POC_TEXT", "test event")
	t.Setenv("POC_APP_ID", "0")
	t.Setenv("POC_APP_HASH", "")
	t.Setenv("POC_BOT_TOKEN", "")
	dir := filepath.Join(t.TempDir(), "proof")
	if _, err := createState(dir, "@test_destination", "test event"); err != nil {
		t.Fatal(err)
	}
	if err := run("send", dir, filepath.Join(t.TempDir(), "session"), 0, false, true); err == nil {
		t.Fatal("send accepted missing app and bot credentials")
	}
	if _, err := os.Stat(filepath.Join(dir, "attempts.jsonl")); !os.IsNotExist(err) {
		t.Fatal("attempt recorded with invalid credentials")
	}
}
