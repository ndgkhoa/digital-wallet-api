package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/httpserver"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry"
	"github.com/ndgkhoa/digital-wallet-api/migrations"
)

// process is what serve and work both start with: logs, traces, the database, metrics and the admin port.
type process struct {
	logger   *slog.Logger
	db       *postgres.DB
	registry *prometheus.Registry
	admin    http.Handler
	stop     func(context.Context) error
}

func startProcess(ctx context.Context, cfg Config, info Info, service string) (*process, error) {
	logger, level := newLogger(cfg, info)
	stopTracing, err := telemetry.SetupTracing(ctx, telemetry.TracingConfig{
		Endpoint: cfg.OTLPEndpoint, Service: service, Version: info.Version, Env: string(cfg.Env),
	})
	if err != nil {
		return nil, err
	}
	db, err := connect(ctx, cfg)
	if err != nil {
		return nil, errors.Join(err, stopTracing(context.WithoutCancel(ctx)))
	}
	stop := func(ctx context.Context) error {
		db.Close()
		return stopTracing(ctx)
	}
	schema, err := postgres.NewSchemaCheck(db, migrations.FS)
	if err != nil {
		return nil, errors.Join(err, stop(context.WithoutCancel(ctx)))
	}
	registry := telemetry.NewRegistry()
	if err := registry.Register(db.PoolCollector()); err != nil {
		return nil, errors.Join(fmt.Errorf("register pool metrics: %w", err), stop(context.WithoutCancel(ctx)))
	}
	admin := httpserver.NewAdminHandler(httpserver.AdminDeps{
		Logger: logger, Level: level, Registry: registry,
		Checks: []httpserver.Check{{Name: "postgres", Run: db.Ping}, {Name: "schema", Run: schema.Check}},
	})
	return &process{logger: logger, db: db, registry: registry, admin: admin, stop: stop}, nil
}

// server is the HTTP server settings every listener shares.
func (h HTTPConfig) server() httpserver.Config {
	return httpserver.Config{
		ReadHeaderTimeout: h.ReadHeaderTimeout, ReadTimeout: h.ReadTimeout, WriteTimeout: h.WriteTimeout,
		IdleTimeout: h.IdleTimeout, MaxHeaderBytes: h.MaxHeaderBytes, ShutdownTimeout: h.ShutdownTimeout,
	}
}
