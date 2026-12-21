package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/ndgkhoa/digital-wallet-api/internal/jobs"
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

// Work runs River jobs and the admin port until ctx ends, then lets running jobs finish within the soft stop timeout.
func Work(ctx context.Context, cfg Config, info Info) (err error) {
	if cfg.DB.URL == "" {
		return errors.New("WALLET_DB_URL is required")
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
	client, err := jobs.NewClient(db.Pool(), logger, jobs.Config{Concurrency: cfg.Worker.Concurrency, SoftStopTimeout: cfg.Worker.SoftStopTimeout})
	if err != nil {
		return err
	}
	admin := httpserver.NewAdminHandler(httpserver.AdminDeps{
		Logger: logger, Level: level, Registry: telemetry.NewRegistry(),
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
