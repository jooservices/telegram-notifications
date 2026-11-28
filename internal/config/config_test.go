package config

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

func TestLoadDefaultsAndOverrides(t *testing.T) {
	t.Setenv("OPERATOR_API_KEY", "test-only-operator-key-with-32-characters")
	t.Setenv("REGISTRY_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/testdb?sslmode=disable")
	t.Setenv("HTTP_ADDR", "")
	t.Setenv("READY_TIMEOUT", "")
	settings, err := Load()
	if err != nil || settings.ListenAddress != "127.0.0.1:8080" || settings.ReadyTimeout != 2*time.Second {
		t.Fatalf("default config = %+v, %v", settings, err)
	}
	t.Setenv("HTTP_ADDR", "127.0.0.1:9000")
	t.Setenv("READY_TIMEOUT", "750ms")
	settings, err = Load()
	if err != nil || settings.ListenAddress != "127.0.0.1:9000" || settings.ReadyTimeout != 750*time.Millisecond {
		t.Fatalf("overridden config = %+v, %v", settings, err)
	}
}

func TestLoadRejectsInvalidSettingsWithoutLeakingCredentials(t *testing.T) {
	t.Setenv("OPERATOR_API_KEY", "test-only-operator-key-with-32-characters")
	t.Setenv("REGISTRY_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	cases := []struct {
		name, address, dsn, timeout string
	}{
		{"address", "invalid", "postgres://secret:secret@localhost/test", ""},
		{"missing database", "127.0.0.1:8080", "", ""},
		{"wrong scheme", "127.0.0.1:8080", "http://secret:secret@localhost/test", ""},
		{"invalid timeout", "127.0.0.1:8080", "postgres://secret:secret@localhost/test", "later"},
		{"zero timeout", "127.0.0.1:8080", "postgres://secret:secret@localhost/test", "0s"},
		{"large timeout", "127.0.0.1:8080", "postgres://secret:secret@localhost/test", "11s"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HTTP_ADDR", tc.address)
			t.Setenv("DATABASE_URL", tc.dsn)
			t.Setenv("READY_TIMEOUT", tc.timeout)
			_, err := Load()
			if err == nil || strings.Contains(err.Error(), "secret") {
				t.Fatalf("unsafe config error: %v", err)
			}
		})
	}
}

func TestLoadRejectsMissingOperatorAndEncryptionKeys(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://secret:secret@localhost/testdb")
	t.Setenv("HTTP_ADDR", "127.0.0.1:8080")
	t.Setenv("READY_TIMEOUT", "1s")
	t.Setenv("OPERATOR_API_KEY", "short")
	t.Setenv("REGISTRY_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	if _, err := Load(); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("unsafe operator key error: %v", err)
	}
	t.Setenv("OPERATOR_API_KEY", "test-only-operator-key-with-32-characters")
	for _, key := range []string{"not-base64", "c2hvcnQ="} {
		t.Setenv("REGISTRY_ENCRYPTION_KEY", key)
		if _, err := Load(); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatalf("unsafe encryption key error: %v", err)
		}
	}
}
