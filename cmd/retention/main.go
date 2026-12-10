package main

import (
	"context"
	"errors"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jooservices/telegram-notifications/internal/errtrack"
	"github.com/jooservices/telegram-notifications/internal/retention"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	flush, err := errtrack.Start("retention")
	if err != nil {
		return err
	}
	defer flush()
	defer errtrack.Recover() // a panic is reported, flushed and raised again
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return errors.New("DATABASE_URL is required")
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return errors.New("invalid PostgreSQL connection settings")
	}
	defer pool.Close()
	counts, err := retention.New(pool).Run(ctx)
	if err != nil {
		errtrack.CaptureError(err, nil) // the log line stays redacted; the scrubbed original goes to Sentry
		return errors.New("retention cleanup failed")
	}
	log.Printf("retention cleanup: text=%d audit=%d metadata=%d", counts.TextPurged, counts.AuditPurged, counts.MetadataPurged)
	return nil
}
