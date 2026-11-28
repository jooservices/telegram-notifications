package config

import (
	"strings"
	"testing"
	"time"
)

func TestLoadDefaultsAndOverrides(t *testing.T) {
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
