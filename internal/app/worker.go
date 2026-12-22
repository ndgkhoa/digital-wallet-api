package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/ndgkhoa/digital-wallet-api/internal/jobs"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/httpserver"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry/logkey"
	"github.com/ndgkhoa/digital-wallet-api/migrations"
)

type WorkerConfig struct {
	Concurrency     int           `env:"CONCURRENCY" envDefault:"10"`
	SoftStopTimeout time.Duration `env:"SOFT_STOP_TIMEOUT" envDefault:"20s"`
}

// Work runs River jobs and the admin port until ctx ends, then drains running jobs.
func Work(ctx context.Context, cfg Config, info Info) (err error) {
	if cfg.DB.URL == "" || cfg.Bank.URL == "" {
		return errors.New("WALLET_DB_URL and WALLET_BANK_URL are required")
	}
	if cfg.Worker.Concurrency <= 0 || cfg.Worker.SoftStopTimeout <= 0 {
		return errors.New("WALLET_WORKER_CONCURRENCY and WALLET_WORKER_SOFT_STOP_TIMEOUT must be positive")
	}
	logger, level := newLogger(cfg, info)
	logger.InfoContext(ctx, "worker starting", slog.Int(logkey.Concurrency, cfg.Worker.Concurrency), slog.String(logkey.AdminAddr, cfg.Admin.Addr))
	db, err := connect(ctx, cfg)
	if err != nil {
		return err
	}
	defer db.Close()
	schema, err := postgres.NewSchemaCheck(db, migrations.FS)
	if err != nil {
		return err
	}
	registry := telemetry.NewRegistry()
	ledgerService, err := ledger.NewService(ledger.Deps{DB: db})
	if err != nil {
		return err
	}
	services, err := newJobServices(cfg, db, ledgerService, registry, logger, clock.System{})
	if err != nil {
		return err
	}
	client, err := jobs.NewClient(db.Pool(), logger,
		jobs.Config{Concurrency: cfg.Worker.Concurrency, SoftStopTimeout: cfg.Worker.SoftStopTimeout}, services.workers())
	if err != nil {
		return err
	}
	// Only the worker reports these gauges: they describe the whole database.
	if err := registry.Register(newFundingCollector(services.payouts, ledgerService, clock.System{})); err != nil {
		return fmt.Errorf("register funding metrics: %w", err)
	}
	admin := httpserver.NewAdminHandler(httpserver.AdminDeps{
		Logger: logger, Level: level, Registry: registry,
		Checks: []httpserver.Check{{Name: "postgres", Run: db.Ping}, {Name: "schema", Run: schema.Check}},
	})
	group, groupCtx := errgroup.WithContext(ctx)
	group.Go(func() error {
		if err := client.Start(groupCtx); err != nil {
			return fmt.Errorf("start jobs: %w", err)
		}
		<-client.Stopped()
		logger.InfoContext(context.WithoutCancel(ctx), "jobs stopped")
		return nil
	})
	group.Go(func() error {
		return serveAll(groupCtx, logger, httpserver.Config{
			ReadHeaderTimeout: cfg.HTTP.ReadHeaderTimeout, ReadTimeout: cfg.HTTP.ReadTimeout, WriteTimeout: cfg.HTTP.WriteTimeout,
			IdleTimeout: cfg.HTTP.IdleTimeout, MaxHeaderBytes: cfg.HTTP.MaxHeaderBytes, ShutdownTimeout: cfg.HTTP.ShutdownTimeout,
		}, map[string]server{"admin": {addr: cfg.Admin.Addr, handler: admin}})
	})
	return group.Wait()
}
