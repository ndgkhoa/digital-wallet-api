package funding

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/limits"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
)

// withdrawalRejections are final: stored with the key and replayed on retry.
var withdrawalRejections = []struct {
	err  error
	code string
}{
	{ledger.ErrInsufficientFunds, "insufficient_funds"},
	{limits.ErrExceeded, "limit_exceeded"},
	{ErrWalletFrozen, "wallet_frozen"},
}

type WithdrawalsConfig struct {
	MaxAmount int64
	Limits    *limits.Checker
}

type WithdrawalsDeps struct {
	DB       *postgres.DB
	Ledger   *ledger.Service
	Identity *identity.Service
	Keys     *idempotency.Keys
	Events   Events
	Accounts *AccountCipher
	Clock    clock.Clock
}

// Withdrawals holds the money and leaves the bank to a job.
type Withdrawals struct {
	cfg  WithdrawalsConfig
	deps WithdrawalsDeps
	repo *repository
}

// WithdrawalResult says whether an earlier request was replayed.
type WithdrawalResult struct {
	Withdrawal Withdrawal
	Replayed   bool
}

func NewWithdrawals(cfg WithdrawalsConfig, deps WithdrawalsDeps) (*Withdrawals, error) {
	if deps.DB == nil || deps.Ledger == nil || deps.Identity == nil || deps.Keys == nil || deps.Events == nil || deps.Accounts == nil || deps.Clock == nil {
		return nil, errors.New("withdrawals need a database, the ledger, identity, idempotency keys, events, an account cipher and a clock")
	}
	if cfg.MaxAmount <= 0 || cfg.Limits == nil {
		return nil, errors.New("withdrawals need a maximum amount and limits")
	}
	return &Withdrawals{cfg: cfg, deps: deps, repo: newRepository(deps.DB.Pool())}, nil
}

// Withdraw checks the PIN, claims the key, then holds the amount.
func (s *Withdrawals) Withdraw(ctx context.Context, cmd WithdrawCommand) (WithdrawalResult, error) {
	if err := cmd.validate(s.cfg.MaxAmount); err != nil {
		return WithdrawalResult{}, err
	}
	if err := s.deps.Identity.VerifyPIN(ctx, cmd.UserID, cmd.PIN); err != nil {
		return WithdrawalResult{}, err
	}
	claim, err := s.deps.Keys.Claim(ctx, idempotency.Request{
		UserID: cmd.UserID, Key: cmd.IdempotencyKey, Operation: withdrawalOperation, Fingerprint: cmd.fingerprint(s.deps.Accounts),
	})
	if err != nil {
		return WithdrawalResult{}, err
	}
	if claim.Replay != nil {
		return s.replay(ctx, *claim.Replay)
	}
	w, err := s.withdraw(ctx, *claim.Lease, cmd)
	if err == nil {
		return WithdrawalResult{Withdrawal: w}, nil
	}
	if code, ok := withdrawalRejectionCode(err); ok {
		return WithdrawalResult{}, errors.Join(err, s.reject(ctx, *claim.Lease, code))
	}
	return WithdrawalResult{}, errors.Join(err, s.deps.Keys.Release(context.WithoutCancel(ctx), *claim.Lease))
}

// Get shows a withdrawal to the owner of its wallet only.
func (s *Withdrawals) Get(ctx context.Context, userID, id uuid.UUID) (Withdrawal, error) {
	wallet, err := s.deps.Identity.WalletOf(ctx, userID)
	if err != nil {
		return Withdrawal{}, err
	}
	w, err := s.repo.withdrawal(ctx, id)
	if err != nil {
		return Withdrawal{}, err
	}
	if w.walletID != wallet.ID {
		return Withdrawal{}, ErrWithdrawalNotFound
	}
	return w, nil
}

func (s *Withdrawals) withdraw(ctx context.Context, lease idempotency.Lease, cmd WithdrawCommand) (Withdrawal, error) {
	wallet, err := s.deps.Identity.WalletOf(ctx, cmd.UserID)
	if errors.Is(err, identity.ErrWalletNotFound) {
		return Withdrawal{}, identity.ErrUserNotFound
	}
	if err != nil {
		return Withdrawal{}, err
	}
	if err := s.cfg.Limits.CheckAmount(cmd.Amount.Minor()); err != nil {
		return Withdrawal{}, err
	}
	inFlight, err := s.deps.Ledger.SystemAccountID(ctx, ledger.Shard(ledger.WithdrawalsInFlight, wallet.AccountID), cmd.Amount.Currency())
	if err != nil {
		return Withdrawal{}, err
	}
	now := s.deps.Clock.Now()
	w := Withdrawal{
		id: ids.New(), reference: ids.Reference("WDR"), walletID: wallet.ID, accountID: wallet.AccountID,
		amount: cmd.Amount, status: Pending, createdAt: now, updatedAt: now,
	}
	if w.bankAccount, err = s.deps.Accounts.seal(cmd.AccountNumber, w.reference); err != nil {
		return Withdrawal{}, err
	}
	hold, err := ledger.NewEntry(ids.New(), withdrawalHoldKind, w.reference,
		ledger.Debit(wallet.AccountID, cmd.Amount), ledger.Credit(inFlight, cmd.Amount))
	if err != nil {
		return Withdrawal{}, err
	}
	err = s.deps.DB.InTx(ctx, func(tx pgx.Tx) error {
		if _, err := s.deps.Ledger.LockAccounts(ctx, tx, wallet.AccountID, inFlight); err != nil {
			return err
		}
		if err := s.checkWallet(ctx, tx, wallet.ID); err != nil {
			return err
		}
		if err := s.cfg.Limits.Check(ctx, tx, wallet.ID, cmd.Amount.Minor(), now); err != nil {
			return err
		}
		return s.hold(ctx, tx, lease, w, hold)
	})
	if err != nil {
		return Withdrawal{}, fmt.Errorf("request withdrawal: %w", err)
	}
	w.holdEntryID = hold.ID()
	return w, nil
}

// hold commits the entry, the withdrawal, its job and the key together.
func (s *Withdrawals) hold(ctx context.Context, tx pgx.Tx, lease idempotency.Lease, w Withdrawal, entry ledger.Entry) error {
	posted, err := s.deps.Ledger.Post(ctx, tx, entry)
	if err != nil {
		return err
	}
	w.holdEntryID = posted.ID()
	if err := s.repo.WithTx(tx).insertWithdrawal(ctx, w); err != nil {
		return err
	}
	if err := s.deps.Events.WithdrawalRequested(ctx, tx, w.id); err != nil {
		return err
	}
	return s.deps.Keys.Finish(ctx, tx, lease, idempotency.Outcome{ResultID: w.id})
}

// checkWallet reads after the ledger lock, so no freeze slips in between.
func (s *Withdrawals) checkWallet(ctx context.Context, tx pgx.Tx, walletID uuid.UUID) error {
	statuses, err := s.deps.Identity.WalletStatuses(ctx, tx, walletID)
	if err != nil {
		return err
	}
	switch statuses[walletID] {
	case identity.WalletActive:
		return nil
	case identity.WalletFrozen:
		return ErrWalletFrozen
	case identity.WalletClosed:
		return identity.ErrUserNotFound
	}
	return identity.ErrUserNotFound
}

func (s *Withdrawals) reject(ctx context.Context, lease idempotency.Lease, code string) error {
	ctx = context.WithoutCancel(ctx)
	err := s.deps.DB.InTx(ctx, func(tx pgx.Tx) error {
		return s.deps.Keys.Finish(ctx, tx, lease, idempotency.Outcome{ErrorCode: code})
	})
	if err != nil {
		return errors.Join(fmt.Errorf("record rejected withdrawal: %w", err), s.deps.Keys.Release(ctx, lease))
	}
	return nil
}

func (s *Withdrawals) replay(ctx context.Context, outcome idempotency.Outcome) (WithdrawalResult, error) {
	if outcome.ErrorCode != "" {
		for _, r := range withdrawalRejections {
			if r.code == outcome.ErrorCode {
				return WithdrawalResult{}, r.err
			}
		}
		return WithdrawalResult{}, fmt.Errorf("stored rejection %q is unknown", outcome.ErrorCode)
	}
	w, err := s.repo.withdrawal(ctx, outcome.ResultID)
	if err != nil {
		return WithdrawalResult{}, err
	}
	return WithdrawalResult{Withdrawal: w, Replayed: true}, nil
}

func withdrawalRejectionCode(err error) (string, bool) {
	for _, r := range withdrawalRejections {
		if errors.Is(err, r.err) {
			return r.code, true
		}
	}
	return "", false
}

// KeyMismatches compares finished idempotency keys with withdrawals; the invariant checker reads it with any role.
func KeyMismatches(ctx context.Context, db *postgres.DB) (idempotency.Mismatches, error) {
	return newRepository(db.Pool()).keyMismatches(ctx)
}
