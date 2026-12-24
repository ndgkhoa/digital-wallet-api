package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"

	"github.com/gin-gonic/gin"
	"golang.org/x/sync/errgroup"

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

type server struct {
	addr    string
	handler http.Handler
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
	if err := errors.Join(cfg.requireServeSettings(), cfg.requireGRPC()); err != nil {
		return err
	}
	logger, level := newLogger(cfg, info)
	logger.InfoContext(ctx, "service starting",
		slog.String(logkey.Addr, cfg.HTTP.Addr),
		slog.String(logkey.AdminAddr, cfg.Admin.Addr),
		slog.String(logkey.BusinessTimezone, cfg.BusinessTimezone),
		slog.Bool(logkey.TracingEnabled, cfg.OTLPEndpoint != ""),
	)
	if cfg.Env != EnvLocal {
		gin.SetMode(gin.ReleaseMode)
	}

	shutdownTracing, err := telemetry.SetupTracing(ctx, telemetry.TracingConfig{
		Endpoint: cfg.OTLPEndpoint, Service: serviceName, Version: info.Version, Env: string(cfg.Env),
	})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, shutdownTracing(context.WithoutCancel(ctx))) }()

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
	if err := registry.Register(db.PoolCollector()); err != nil {
		return fmt.Errorf("register pool metrics: %w", err)
	}
	deps, err := newDomain(ctx, cfg, db, registry, logger)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, deps.close()) }()
	router, err := httpapi.NewRouter( //nolint:contextcheck // handlers use each request's own context
		httpapi.RouterConfig{
			TrustedProxies: cfg.HTTP.TrustedProxies, RequestTimeout: cfg.HTTP.RequestTimeout, BodyLimit: cfg.HTTP.BodyLimit,
			BankCallbackSecret: []byte(cfg.Bank.CallbackSecret),
		},
		httpapi.RouterDeps{
			Logger:       logger,
			Metrics:      httpserver.NewMetrics(registry),
			Registry:     registry,
			Identity:     deps.identity,
			Ledger:       deps.ledger,
			Transfers:    deps.transfers,
			AccessTokens: deps.accessTokens,
			Limiter:      deps.limiter,
			Deposits:     deps.deposits,
			Withdrawals:  deps.withdrawals,
			Payments:     deps.payments,
			Reconcile:    deps.reconcile,
			Inbox:        deps.inbox,
			Clock:        deps.clock,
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
	grpcServer, err := newGRPCServer(cfg, db, deps, registry, logger)
	if err != nil {
		return err
	}
	group, groupCtx := errgroup.WithContext(ctx)
	group.Go(func() error {
		return serveAll(groupCtx, logger, serverConfig, map[string]server{
			"public": {addr: cfg.HTTP.Addr, handler: router},
			"admin":  {addr: cfg.Admin.Addr, handler: admin},
		})
	})
	group.Go(func() error { return serveGRPC(groupCtx, logger, cfg.GRPC.Addr, grpcServer, cfg.HTTP.ShutdownTimeout) })
	return group.Wait()
}

func newLogger(cfg Config, info Info) (*slog.Logger, *slog.LevelVar) {
	level := new(slog.LevelVar)
	level.Set(cfg.LogLevel)
	logger := telemetry.NewLogger(info.Stdout, telemetry.LoggerConfig{
		Level:   level,
		Service: serviceName,
		Version: info.Version,
		Env:     string(cfg.Env),
	})
	return logger, level
}

// serveAll binds every address first, so a taken port fails start-up at once.
func serveAll(ctx context.Context, logger *slog.Logger, cfg httpserver.Config, servers map[string]server) error {
	var listenConfig net.ListenConfig
	listeners := make(map[string]net.Listener, len(servers))
	for name, s := range servers {
		listener, err := listenConfig.Listen(ctx, "tcp", s.addr)
		if err != nil {
			closeAll(listeners)
			return fmt.Errorf("listen for %s server on %s: %w", name, s.addr, err)
		}
		listeners[name] = listener
	}

	group, groupCtx := errgroup.WithContext(ctx)
	for name, s := range servers {
		listener := listeners[name]
		group.Go(func() error {
			logger.InfoContext(groupCtx, "server started", slog.String(logkey.Server, name), slog.String(logkey.Addr, listener.Addr().String()))
			return httpserver.Serve(groupCtx, httpserver.New(cfg, s.handler), listener, cfg.ShutdownTimeout)
		})
	}
	err := group.Wait()
	logger.InfoContext(context.WithoutCancel(ctx), "servers stopped")
	return err
}

func closeAll(listeners map[string]net.Listener) {
	for _, listener := range listeners {
		_ = listener.Close()
	}
}
