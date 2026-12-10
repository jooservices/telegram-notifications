package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jooservices/telegram-notifications/internal/config"
	"github.com/jooservices/telegram-notifications/internal/console"
	consoledb "github.com/jooservices/telegram-notifications/internal/console/postgres"
	"github.com/jooservices/telegram-notifications/internal/errtrack"
	"github.com/jooservices/telegram-notifications/internal/health"
	"github.com/jooservices/telegram-notifications/internal/producer"
	producerdb "github.com/jooservices/telegram-notifications/internal/producer/postgres"
	"github.com/jooservices/telegram-notifications/internal/registry"
	"github.com/jooservices/telegram-notifications/internal/registry/httpapi"
	registrydb "github.com/jooservices/telegram-notifications/internal/registry/postgres"
	"github.com/jooservices/telegram-notifications/internal/registry/telegram"
	"github.com/jooservices/telegram-notifications/internal/summary"
	"github.com/jooservices/telegram-notifications/internal/webui"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func run(ctx context.Context) (err error) {
	flush, err := errtrack.Start("api")
	if err != nil {
		return err
	}
	defer flush()
	defer func() { errtrack.CaptureError(err, nil) }() // runs before flush: the error that ends the process is reported
	defer errtrack.Recover()                           // runs first: a panic is reported, flushed and raised again
	settings, err := config.Load()
	if err != nil {
		return err
	}
	pool, err := pgxpool.New(ctx, settings.DatabaseURL)
	if err != nil {
		return errors.New("invalid PostgreSQL connection settings")
	}
	defer pool.Close()
	box := registry.NewAESBox(settings.RegistryKey)
	store := registrydb.New(pool)
	service := registry.New(store, telegram.New(settings.TelegramAPIURL), box)

	accounts := console.New(consoledb.New(pool), console.DefaultIterations)
	if settings.InitialAdminUsername != "" {
		created, err := accounts.EnsureInitialUser(ctx, settings.InitialAdminUsername, settings.InitialAdminPassword)
		if err != nil {
			return err
		}
		if created {
			log.Print("created the initial console account")
		}
	}

	mux := http.NewServeMux()
	health.Register(mux, store, settings.ReadyTimeout)
	httpapi.Register(mux, service, producer.New(producerdb.New(pool), settings.OperatorAPIKey, settings.MaxPending), settings.OperatorAPIKey,
		httpapi.WithConsole(accounts), httpapi.WithDashboard(summary.New(pool, settings.MaxPending)))
	mux.Handle("/", webui.Handler())
	server := &http.Server{
		Handler:           errtrack.Handler(mux),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	listener, err := net.Listen("tcp", settings.ListenAddress)
	if err != nil {
		return errors.New("cannot bind HTTP_ADDR")
	}
	log.Printf("HTTP API listening on %s", listener.Addr())
	return serve(ctx, server, listener, 10*time.Second)
}

func serve(ctx context.Context, server *http.Server, listener net.Listener, shutdownTimeout time.Duration) error {
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	select {
	case err := <-served:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		return server.Shutdown(shutdown)
	}
}
