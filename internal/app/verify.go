package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/ndgkhoa/digital-wallet-api/internal/banksim"
	"github.com/ndgkhoa/digital-wallet-api/internal/funding"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry/logkey"
	"github.com/ndgkhoa/digital-wallet-api/internal/transfer"
)

// simulatorTimeout bounds the one call to the bank simulator's totals.
const simulatorTimeout = 10 * time.Second

// ErrLedgerInconsistent means a balance, an entry, a key or a bank total disagrees with the rest.
var ErrLedgerInconsistent = errors.New("the invariant check found records that disagree")

// VerifyOptions names the bank simulator to compare totals with; empty skips the comparison.
type VerifyOptions struct {
	SimulatorURL string
}

// findings counts what each invariant found wrong; all zero means the books hold.
type findings struct {
	ledger                   ledger.VerifyReport
	transferKeysWithoutRow   int64
	transfersWithoutKey      int64
	withdrawalKeysWithoutRow int64
	withdrawalsWithoutKey    int64
	bank                     *bankComparison
}

// bankComparison is the simulator's totals beside ours, after the system went quiet.
type bankComparison struct {
	theirs    banksim.Totals
	ours      funding.BankTotals
	unsettled int64
}

// Verify checks the invariants after load, a crash or a restore: the ledger balances, balances match postings,
// every finished idempotency key names its transfer or withdrawal and back, and, given the simulator, the bank's
// totals match ours. Any role that reads will do.
func Verify(ctx context.Context, cfg Config, info Info, opts VerifyOptions) error {
	if cfg.DB.URL == "" {
		return errors.New("WALLET_DB_URL is required")
	}
	logger, _ := newLogger(cfg, info)
	db, err := connect(ctx, cfg)
	if err != nil {
		return err
	}
	defer db.Close()
	f, err := check(ctx, db, opts)
	if err != nil {
		return err
	}
	attrs := f.attrs()
	if !f.ok() {
		logger.LogAttrs(ctx, slog.LevelError, "invariants broken", attrs...)
		return fmt.Errorf("%w: %d accounts, %d entries, %d+%d transfer and %d+%d withdrawal key mismatches, bank totals %s",
			ErrLedgerInconsistent, len(f.ledger.MismatchedAccounts), len(f.ledger.UnbalancedEntries),
			f.transferKeysWithoutRow, f.transfersWithoutKey, f.withdrawalKeysWithoutRow, f.withdrawalsWithoutKey, f.bankVerdict())
	}
	logger.LogAttrs(ctx, slog.LevelInfo, "invariants hold", attrs...)
	return nil
}

func check(ctx context.Context, db *postgres.DB, opts VerifyOptions) (findings, error) {
	ledgerService, err := ledger.NewService(ledger.Deps{DB: db})
	if err != nil {
		return findings{}, err
	}
	var f findings
	if f.ledger, err = ledgerService.Verify(ctx); err != nil {
		return findings{}, err
	}
	transfers, err := transfer.KeyMismatches(ctx, db)
	if err != nil {
		return findings{}, err
	}
	withdrawals, err := funding.KeyMismatches(ctx, db)
	if err != nil {
		return findings{}, err
	}
	f.transferKeysWithoutRow, f.transfersWithoutKey = transfers.KeysWithoutResult, transfers.ResultsWithoutKey
	f.withdrawalKeysWithoutRow, f.withdrawalsWithoutKey = withdrawals.KeysWithoutResult, withdrawals.ResultsWithoutKey
	if opts.SimulatorURL != "" {
		if f.bank, err = compareBank(ctx, db, opts.SimulatorURL); err != nil {
			return findings{}, err
		}
	}
	return f, nil
}

// compareBank reads the simulator's totals and ours; it fails only on what both books have settled.
func compareBank(ctx context.Context, db *postgres.DB, simulatorURL string) (*bankComparison, error) {
	ours, err := funding.TotalsOf(ctx, db)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, simulatorTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, simulatorURL+"/v1/totals", nil)
	if err != nil {
		return nil, fmt.Errorf("build simulator request: %w", err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("read the simulator's totals: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("read the simulator's totals: %s", response.Status)
	}
	var theirs banksim.Totals
	if err := json.NewDecoder(response.Body).Decode(&theirs); err != nil {
		return nil, fmt.Errorf("decode the simulator's totals: %w", err)
	}
	return &bankComparison{theirs: theirs, ours: ours, unsettled: ours.Unsettled}, nil
}

func (f findings) ok() bool {
	return f.ledger.OK() && f.transferKeysWithoutRow == 0 && f.transfersWithoutKey == 0 &&
		f.withdrawalKeysWithoutRow == 0 && f.withdrawalsWithoutKey == 0 && (f.bank == nil || f.bank.matches())
}

// matches ignores nothing: run it once the system is quiet, when no withdrawal waits for the bank.
func (b *bankComparison) matches() bool {
	return b.theirs.Deposited == b.ours.Deposited && b.theirs.PaidOut == b.ours.PaidOut && b.unsettled == 0
}

func (f findings) bankVerdict() string {
	switch {
	case f.bank == nil:
		return "not compared"
	case f.bank.matches():
		return "match"
	}
	return fmt.Sprintf("differ (bank %d in, %d out; wallet %d in, %d out; %d withdrawals unsettled)",
		f.bank.theirs.Deposited, f.bank.theirs.PaidOut, f.bank.ours.Deposited, f.bank.ours.PaidOut, f.bank.unsettled)
}

func (f findings) attrs() []slog.Attr {
	attrs := []slog.Attr{
		slog.Int(logkey.MismatchedAccounts, len(f.ledger.MismatchedAccounts)),
		slog.Int(logkey.UnbalancedEntries, len(f.ledger.UnbalancedEntries)),
		slog.Int64(logkey.TransferKeysWithoutTransfer, f.transferKeysWithoutRow),
		slog.Int64(logkey.TransfersWithoutKey, f.transfersWithoutKey),
		slog.Int64(logkey.WithdrawalKeysWithoutWithdrawal, f.withdrawalKeysWithoutRow),
		slog.Int64(logkey.WithdrawalsWithoutKey, f.withdrawalsWithoutKey),
	}
	return append(attrs, slog.String(logkey.BankTotals, f.bankVerdict()))
}
