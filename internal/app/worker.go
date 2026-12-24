package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"golang.org/x/sync/errgroup"

	"github.com/ndgkhoa/digital-wallet-api/internal/jobs"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry/logkey"
)

// workerServiceName tells the worker's spans apart from the API's in a trace.
const workerServiceName = "digital-wallet-api-worker"

type WorkerConfig struct {
	Concurrency     int           `env:"CONCURRENCY" envDefault:"20"`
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
	p, err := startProcess(ctx, cfg, info, workerServiceName)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, p.stop(context.WithoutCancel(ctx))) }()
	logger, db, registry := p.logger, p.db, p.registry
	logger.InfoContext(ctx, "worker starting", slog.Int(logkey.Concurrency, cfg.Worker.Concurrency), slog.String(logkey.AdminAddr, cfg.Admin.Addr),
		slog.Bool(logkey.TracingEnabled, cfg.OTLPEndpoint != ""))
	ledgerService, err := ledger.NewService(ledger.Deps{DB: db})
	if err != nil {
		return err
	}
	services, err := newJobServices(cfg, db, ledgerService, registry, logger, clock.System{})
	if err != nil {
		return err
	}
	inconsistencies := prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "wallet_ledger_inconsistencies",
		Help: "Accounts and entries the last ledger check found wrong; anything above zero is a page.",
	})
	workers := services.workers()
	workers.Reconciliation = jobs.Reconciliation{Reconciler: services.reconcile, Ledger: ledgerService, Inconsistencies: inconsistencies}
	client, err := jobs.NewClient(db.Pool(), logger,
		jobs.Config{Concurrency: cfg.Worker.Concurrency, SoftStopTimeout: cfg.Worker.SoftStopTimeout}, workers)
	if err != nil {
		return err
	}
	services.webhookJobs.Attach(client)
	// Only the worker reports these gauges: they describe the whole database.
	for _, collector := range []prometheus.Collector{
		newFundingCollector(services.payouts, ledgerService, clock.System{}),
		newReconcileCollector(services.reconcile, clock.System{}),
		newJobsCollector(backlogOf(db.Pool()), clock.System{}),
		inconsistencies,
	} {
		if err := registry.Register(collector); err != nil {
			return fmt.Errorf("register worker metrics: %w", err)
		}
	}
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
		return serveAll(groupCtx, logger, cfg.HTTP.server(), map[string]server{"admin": {addr: cfg.Admin.Addr, handler: p.admin}})
	})
	return group.Wait()
}
