package app

import (
	"context"
	"errors"
	"log/slog"

	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry/logkey"
	"github.com/ndgkhoa/digital-wallet-api/internal/reconcile"
)

// ReconcileOptions name a finished business date and, for a file an operator brings, its bytes.
type ReconcileOptions struct {
	Date string
	File []byte
}

// Reconcile imports a date's file, from the bank unless one is given, and matches it against the ledger.
func Reconcile(ctx context.Context, cfg Config, info Info, opts ReconcileOptions) error {
	if cfg.DB.URL == "" || cfg.Bank.URL == "" {
		return errors.New("WALLET_DB_URL and WALLET_BANK_URL are required")
	}
	date, err := reconcile.ParseDate(opts.Date)
	if err != nil {
		return err
	}
	logger, _ := newLogger(cfg, info)
	db, err := connect(ctx, cfg)
	if err != nil {
		return err
	}
	defer db.Close()
	ledgerService, err := ledger.NewService(ledger.Deps{DB: db})
	if err != nil {
		return err
	}
	services, err := newJobServices(cfg, db, ledgerService, telemetry.NewRegistry(), logger, clock.System{})
	if err != nil {
		return err
	}
	if opts.File != nil {
		_, err = services.reconcile.Import(ctx, date, reconcile.Upload, opts.File)
	} else {
		_, err = services.reconcile.Fetch(ctx, date)
	}
	if err != nil {
		return err
	}
	summary, err := services.reconcile.Run(ctx, date)
	if err != nil {
		return err
	}
	breaks := 0
	for _, n := range summary.Breaks {
		breaks += n
	}
	logger.InfoContext(ctx, "reconciled",
		slog.String(logkey.BusinessDate, opts.Date), slog.Int(logkey.Matched, summary.Matched), slog.Int(logkey.Breaks, breaks),
		slog.Int(logkey.Opened, summary.Opened), slog.Int(logkey.Changed, summary.Changed), slog.Int(logkey.Cleared, summary.Cleared))
	return nil
}
