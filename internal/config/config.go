package config

import (
	"encoding/base64"
	"errors"
	"net"
	"net/url"
	"os"
	"strconv"
	"time"
)

// Config is the validated runtime configuration for the API process.
type Config struct {
	ListenAddress          string
	DatabaseURL            string
	ReadyTimeout           time.Duration
	OperatorAPIKey         string
	RegistryKey            [32]byte
	MaxPending             int
	BotMinInterval         time.Duration
	DestinationMinInterval time.Duration
	MaxSendAttempts        int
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
	operatorKey := os.Getenv("OPERATOR_API_KEY")
	if len(operatorKey) < 32 {
		return Config{}, errors.New("OPERATOR_API_KEY must be at least 32 characters")
	}
	registryKey, err := base64.StdEncoding.DecodeString(os.Getenv("REGISTRY_ENCRYPTION_KEY"))
	if err != nil || len(registryKey) != 32 {
		return Config{}, errors.New("REGISTRY_ENCRYPTION_KEY must be base64 encoded 32 bytes")
	}
	var key [32]byte
	copy(key[:], registryKey)
	maxPending := 10000
	if raw := os.Getenv("MAX_PENDING_NOTIFICATIONS"); raw != "" {
		maxPending, err = strconv.Atoi(raw)
		if err != nil || maxPending < 1 || maxPending > 1000000 {
			return Config{}, errors.New("MAX_PENDING_NOTIFICATIONS must be between 1 and 1000000")
		}
	}
	botInterval := time.Second
	if raw := os.Getenv("BOT_MIN_INTERVAL"); raw != "" {
		botInterval, err = time.ParseDuration(raw)
		if err != nil || botInterval < 100*time.Millisecond || botInterval > time.Minute {
			return Config{}, errors.New("BOT_MIN_INTERVAL must be between 100ms and 1m")
		}
	}
	destinationInterval := 2 * time.Second
	if raw := os.Getenv("DESTINATION_MIN_INTERVAL"); raw != "" {
		destinationInterval, err = time.ParseDuration(raw)
		if err != nil || destinationInterval < 100*time.Millisecond || destinationInterval > time.Minute {
			return Config{}, errors.New("DESTINATION_MIN_INTERVAL must be between 100ms and 1m")
		}
	}
	maxAttempts := 5
	if raw := os.Getenv("MAX_SEND_ATTEMPTS"); raw != "" {
		maxAttempts, err = strconv.Atoi(raw)
		if err != nil || maxAttempts < 1 || maxAttempts > 20 {
			return Config{}, errors.New("MAX_SEND_ATTEMPTS must be between 1 and 20")
		}
	}
	return Config{ListenAddress: address, DatabaseURL: dsn, ReadyTimeout: timeout,
		OperatorAPIKey: operatorKey, RegistryKey: key, MaxPending: maxPending,
		BotMinInterval: botInterval, DestinationMinInterval: destinationInterval, MaxSendAttempts: maxAttempts}, nil
}
