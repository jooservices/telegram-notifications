package config

import (
	"errors"
	"net"
	"net/url"
	"os"
	"time"
)

// Config is the validated runtime configuration for the API process.
type Config struct {
	ListenAddress string
	DatabaseURL   string
	ReadyTimeout  time.Duration
}

// Load validates the configuration before opening a listener or connection pool.
func Load() (Config, error) {
	address := os.Getenv("HTTP_ADDR")
	if address == "" {
		address = "127.0.0.1:8080"
	}
	if _, _, err := net.SplitHostPort(address); err != nil {
		return Config{}, errors.New("HTTP_ADDR must be a host:port address")
	}

	dsn := os.Getenv("DATABASE_URL")
	parsed, err := url.Parse(dsn)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "postgres" && parsed.Scheme != "postgresql") {
		return Config{}, errors.New("DATABASE_URL must be a PostgreSQL URL")
	}

	timeout := 2 * time.Second
	if raw := os.Getenv("READY_TIMEOUT"); raw != "" {
		timeout, err = time.ParseDuration(raw)
		if err != nil || timeout <= 0 || timeout > 10*time.Second {
			return Config{}, errors.New("READY_TIMEOUT must be greater than zero and at most 10s")
		}
	}
	return Config{ListenAddress: address, DatabaseURL: dsn, ReadyTimeout: timeout}, nil
}
