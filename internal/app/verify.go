package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry/logkey"
)

// ErrLedgerInconsistent means a balance disagrees with its postings or an entry does not balance.
var ErrLedgerInconsistent = errors.New("the ledger check found accounts or entries that disagree")

// Verify recomputes every balance from the postings, as after restoring a backup; any role that reads will do.
func Verify(ctx context.Context, cfg Config, info Info) error {
	if cfg.DB.URL == "" {
		return errors.New("WALLET_DB_URL is required")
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
	report, err := ledgerService.Verify(ctx)
	if err != nil {
		return err
	}
	attrs := []slog.Attr{
		slog.Int(logkey.MismatchedAccounts, len(report.MismatchedAccounts)), slog.Int(logkey.UnbalancedEntries, len(report.UnbalancedEntries)),
	}
	if !report.OK() {
		logger.LogAttrs(ctx, slog.LevelError, "ledger inconsistent", attrs...)
		return fmt.Errorf("%w: %d accounts, %d entries", ErrLedgerInconsistent, len(report.MismatchedAccounts), len(report.UnbalancedEntries))
	}
	logger.LogAttrs(ctx, slog.LevelInfo, "ledger consistent", attrs...)
	return nil
}
