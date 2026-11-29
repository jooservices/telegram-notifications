package main

import (
	"context"
	"errors"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jooservices/telegram-notifications/internal/config"
	"github.com/jooservices/telegram-notifications/internal/dispatch"
	dispatchdb "github.com/jooservices/telegram-notifications/internal/dispatch/postgres"
	"github.com/jooservices/telegram-notifications/internal/dispatch/telegram"
	"github.com/jooservices/telegram-notifications/internal/registry"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

// run sends at most one notification. Continuous dispatch and shared pacing
// are added by the next delivery increment.
func run(ctx context.Context) error {
	settings, err := config.Load()
	if err != nil {
		return err
	}
	pool, err := pgxpool.New(ctx, settings.DatabaseURL)
	if err != nil {
		return errors.New("invalid PostgreSQL connection settings")
	}
	defer pool.Close()
	worker := dispatch.New(dispatchdb.New(pool), telegram.New("https://api.telegram.org", registry.NewAESBox(settings.RegistryKey)), 30*time.Second, 1,
		dispatch.Policy{BotInterval: settings.BotMinInterval, DestinationInterval: settings.DestinationMinInterval, MaxSendAttempts: settings.MaxSendAttempts})
	count, err := worker.RunOnce(ctx)
	if err == nil {
		log.Printf("processed %d notification", count)
	}
	return err
}
