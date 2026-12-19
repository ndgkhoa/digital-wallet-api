package app

import (
	"context"
	"errors"
	"io"
	"log/slog"

	"github.com/gin-gonic/gin"

	"github.com/ndgkhoa/digital-wallet-api/internal/httpapi"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/httpserver"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry/logkey"
	"github.com/ndgkhoa/digital-wallet-api/migrations"
)

const serviceName = "digital-wallet-api"

type Info struct {
	Version string
	Stdout  io.Writer
}

func newLogger(cfg Config, info Info) (*slog.Logger, *slog.LevelVar) {
	level := new(slog.LevelVar)
	level.Set(cfg.LogLevel)
	logger := telemetry.NewLogger(info.Stdout, telemetry.LoggerConfig{
		Level:   level,
		Service: serviceName,
		Version: info.Version,
		Env:     cfg.Env,
	})
	return logger, level
}

func Migrate(ctx context.Context, cfg Config, info Info) error {
	if err := cfg.requireMigrateURL(); err != nil {
		return err
	}
	logger, _ := newLogger(cfg, info)
	if err := postgres.Migrate(ctx, cfg.DB.MigrateURL, migrations.FS, logger); err != nil {
		return err
	}
	logger.InfoContext(ctx, "migrations up to date")
	return nil
}

func Serve(ctx context.Context, cfg Config, info Info) (err error) {
	if err := cfg.requireServeSettings(); err != nil {
		return err
	}
	logger, level := newLogger(cfg, info)
	logger.InfoContext(ctx, "service starting",
		slog.String(logkey.Addr, cfg.HTTP.Addr),
		slog.String(logkey.AdminAddr, cfg.Admin.Addr),
		slog.String(logkey.BusinessTimezone, cfg.BusinessTimezone),
		slog.Bool(logkey.TracingEnabled, cfg.OTLPEndpoint != ""),
	)
	if cfg.Env != "local" {
		gin.SetMode(gin.ReleaseMode)
	}

	shutdownTracing, err := telemetry.SetupTracing(ctx, telemetry.TracingConfig{
		Endpoint: cfg.OTLPEndpoint, Service: serviceName, Version: info.Version, Env: cfg.Env,
	})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, shutdownTracing(context.WithoutCancel(ctx))) }()

	db, err := postgres.Connect(ctx, postgres.Config{
		URL:                    cfg.DB.URL,
		MaxConns:               cfg.DB.MaxConns,
		ConnectTimeout:         cfg.DB.ConnectTimeout,
		StatementTimeout:       cfg.DB.StatementTimeout,
		LockTimeout:            cfg.DB.LockTimeout,
		IdleInTxSessionTimeout: cfg.DB.IdleInTxSessionTimeout,
	})
	if err != nil {
		return err
	}
	defer db.Close()
	schema, err := postgres.NewSchemaCheck(db, migrations.FS)
	if err != nil {
		return err
	}

	registry := telemetry.NewRegistry()
	deps, err := newDomain(ctx, cfg, db, registry)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, deps.close()) }()
	router, err := httpapi.NewRouter( //nolint:contextcheck // handlers use each request's own context
		httpapi.RouterConfig{TrustedProxies: cfg.HTTP.TrustedProxies, RequestTimeout: cfg.HTTP.RequestTimeout, BodyLimit: cfg.HTTP.BodyLimit},
		httpapi.RouterDeps{
			Logger:       logger,
			Metrics:      httpserver.NewMetrics(registry),
			Identity:     deps.identity,
			AccessTokens: deps.accessTokens,
			Limiter:      deps.limiter,
		},
	)
	if err != nil {
		return err
	}
	admin := httpserver.NewAdminHandler(httpserver.AdminDeps{
		Logger:   logger,
		Level:    level,
		Registry: registry,
		Checks: []httpserver.Check{
			{Name: "postgres", Run: db.Ping},
			{Name: "schema", Run: schema.Check},
		},
	})

	serverConfig := httpserver.Config{
		ReadHeaderTimeout: cfg.HTTP.ReadHeaderTimeout,
		ReadTimeout:       cfg.HTTP.ReadTimeout,
		WriteTimeout:      cfg.HTTP.WriteTimeout,
		IdleTimeout:       cfg.HTTP.IdleTimeout,
		MaxHeaderBytes:    cfg.HTTP.MaxHeaderBytes,
		ShutdownTimeout:   cfg.HTTP.ShutdownTimeout,
	}
	return serveAll(ctx, logger, serverConfig, map[string]server{
		"public": {addr: cfg.HTTP.Addr, handler: router},
		"admin":  {addr: cfg.Admin.Addr, handler: admin},
	})
}
