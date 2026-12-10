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
	"github.com/jooservices/telegram-notifications/internal/dispatch/mtproto"
	dispatchdb "github.com/jooservices/telegram-notifications/internal/dispatch/postgres"
	"github.com/jooservices/telegram-notifications/internal/errtrack"
	"github.com/jooservices/telegram-notifications/internal/registry"
)

var newMTProtoClient = mtproto.New

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

// run attempts at most one due notification with shared bot and destination pacing.
func run(ctx context.Context) (err error) {
	flush, err := errtrack.Start("worker")
	if err != nil {
		return err
	}
	defer flush()
	defer func() { errtrack.CaptureError(err, nil) }() // runs before flush: the error that ends the run is reported
	defer errtrack.Recover()                           // runs first: a panic is reported, flushed and raised again
	settings, err := config.Load()
	if err != nil {
		return err
	}
	transport, err := config.LoadMTProtoWorker()
	if err != nil {
		return err
	}
	pool, err := pgxpool.New(ctx, settings.DatabaseURL)
	if err != nil {
		return errors.New("invalid PostgreSQL connection settings")
	}
	defer pool.Close()
	telegram, err := newMTProtoClient(transport.AppID, transport.AppHash, transport.SessionRoot, registry.NewAESBox(settings.RegistryKey))
	if err != nil {
		return err
	}
	worker := dispatch.New(dispatchdb.NewDedup(pool, settings.MaxSendAttempts), telegram, 30*time.Second, 1,
		dispatch.Policy{BotInterval: settings.BotMinInterval, DestinationInterval: settings.DestinationMinInterval,
			MaxSendAttempts: settings.MaxSendAttempts, RetryAmbiguous: true})
	count, err := worker.RunOnce(ctx)
	if err == nil {
		log.Printf("processed %d notification", count)
	}
	return err
}
