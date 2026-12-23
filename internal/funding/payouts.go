package funding

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/bank"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
)

const (
	bankSucceeded = "succeeded"
	bankFailed    = "failed"
)

// ErrPayoutProcessing means the bank has the payout but no final answer yet.
var ErrPayoutProcessing = errors.New("bank is still processing the payout")

// Unsettled counts withdrawals in one status that still wait for the bank.
type Unsettled struct {
	Status WithdrawalStatus
	Count  int64
	Oldest time.Time
}

// BankTotals is what moved through the bank by our books: all deposits, succeeded withdrawals, and
// withdrawals still waiting, which the bank may already have paid.
type BankTotals struct {
	Deposited int64
	PaidOut   int64
	Unsettled int64
}

// BankPayouts is the part of the bank client that pays withdrawals out.
type BankPayouts interface {
	Payout(ctx context.Context, req bank.PayoutRequest) (bank.Transaction, error)
	PayoutByReference(ctx context.Context, reference string) (bank.Transaction, error)
}

type PayoutsDeps struct {
	DB       *postgres.DB
	Ledger   *ledger.Service
	Bank     BankPayouts
	Accounts *AccountCipher
	Clock    clock.Clock
}

// Payouts takes withdrawals to the bank and settles or releases them on its answer.
type Payouts struct {
	deps PayoutsDeps
	repo *repository
}

func NewPayouts(deps PayoutsDeps) (*Payouts, error) {
	if deps.DB == nil || deps.Ledger == nil || deps.Bank == nil || deps.Accounts == nil || deps.Clock == nil {
		return nil, errors.New("payouts need a database, the ledger, the bank, an account cipher and a clock")
	}
	return &Payouts{deps: deps, repo: newRepository(deps.DB.Pool())}, nil
}

// Advance goes as far as the bank allows; safe to repeat after any crash.
func (p *Payouts) Advance(ctx context.Context, id uuid.UUID) (Withdrawal, error) {
	w, err := p.repo.withdrawal(ctx, id)
	if err != nil || w.Final() {
		return w, err
	}
	t, err := p.current(ctx, w)
	switch {
	case errors.Is(err, bank.ErrRejected):
		return p.finish(ctx, w, outcome{status: Failed, reason: reasonBankRejected})
	case err != nil:
		return w, err
	case t.Status == bankSucceeded:
		return p.finish(ctx, w, outcome{status: Succeeded, bankID: t.ID})
	case t.Status == bankFailed:
		return p.finish(ctx, w, outcome{status: Failed, reason: bankFailureReason(t.FailureReason), bankID: t.ID})
	}
	return w, ErrPayoutProcessing
}

// Unsettled is what operators watch: an old one means a stuck bank or worker.
func (p *Payouts) Unsettled(ctx context.Context) ([]Unsettled, error) {
	return p.repo.unsettled(ctx)
}

// Failed counts withdrawals the bank refused or failed; it never goes down.
func (p *Payouts) Failed(ctx context.Context) (int64, error) {
	return p.repo.failed(ctx)
}

// current looks up a payout that may have been sent, and sends one that was not.
func (p *Payouts) current(ctx context.Context, w Withdrawal) (bank.Transaction, error) {
	if w.status == Pending {
		if err := p.markSent(ctx, w.id); err != nil {
			return bank.Transaction{}, err
		}
		return p.send(ctx, w)
	}
	t, err := p.deps.Bank.PayoutByReference(ctx, w.reference)
	switch {
	case errors.Is(err, bank.ErrNotFound):
		return p.send(ctx, w)
	case errors.Is(err, bank.ErrRejected):
		// A refused status query says nothing about the payout, so it must not release the money.
		return t, fmt.Errorf("%w: status query refused: %s", bank.ErrUnavailable, err.Error())
	}
	return t, err
}

// send pays under the withdrawal's ID, so a repeat after a lost reply pays once.
func (p *Payouts) send(ctx context.Context, w Withdrawal) (bank.Transaction, error) {
	number, err := p.deps.Accounts.open(w.bankAccount, w.reference)
	if err != nil {
		return bank.Transaction{}, err
	}
	return p.deps.Bank.Payout(ctx, bank.PayoutRequest{
		IdempotencyKey: w.id.String(), Reference: w.reference, AccountNumber: number,
		Amount: w.amount.Minor(), Currency: string(w.amount.Currency()),
	})
}

// markSent commits before the call, so after a crash we look first.
func (p *Payouts) markSent(ctx context.Context, id uuid.UUID) error {
	return p.deps.DB.InTx(ctx, func(tx pgx.Tx) error {
		locked, err := p.repo.WithTx(tx).lockWithdrawal(ctx, id)
		if err != nil || locked.status != Pending {
			return err
		}
		if err := locked.transition(Processing, p.deps.Clock.Now()); err != nil {
			return err
		}
		return p.repo.WithTx(tx).updateWithdrawal(ctx, locked)
	})
}

// finish posts the outcome once, under the withdrawal's row lock.
func (p *Payouts) finish(ctx context.Context, w Withdrawal, o outcome) (Withdrawal, error) {
	accounts, err := p.accounts(ctx, w)
	if err != nil {
		return Withdrawal{}, err
	}
	var done Withdrawal
	err = p.deps.DB.InTx(ctx, func(tx pgx.Tx) error {
		var postErr error
		done, postErr = p.post(ctx, tx, w.id, o, accounts)
		return postErr
	})
	if err != nil {
		return Withdrawal{}, fmt.Errorf("finish withdrawal %s: %w", w.id, err)
	}
	return done, nil
}

// outcome is the bank's definite answer about a payout.
type outcome struct {
	status WithdrawalStatus
	reason string
	bankID string
}

type payoutAccounts struct {
	inFlight   uuid.UUID
	settlement uuid.UUID
}

// accounts reads outside the transaction; the hold's shard is the wallet's.
func (p *Payouts) accounts(ctx context.Context, w Withdrawal) (payoutAccounts, error) {
	currency := w.amount.Currency()
	inFlight, err := p.deps.Ledger.SystemAccountID(ctx, ledger.Shard(ledger.WithdrawalsInFlight, w.accountID), currency)
	if err != nil {
		return payoutAccounts{}, err
	}
	settlement, err := p.deps.Ledger.SystemAccountID(ctx, ledger.Shard(ledger.BankSettlement, w.accountID), currency)
	if err != nil {
		return payoutAccounts{}, err
	}
	return payoutAccounts{inFlight: inFlight, settlement: settlement}, nil
}

// post does nothing for a withdrawal another job already finished.
func (p *Payouts) post(ctx context.Context, tx pgx.Tx, id uuid.UUID, o outcome, accounts payoutAccounts) (Withdrawal, error) {
	repo := p.repo.WithTx(tx)
	w, err := repo.lockWithdrawal(ctx, id)
	if err != nil || w.Final() {
		return w, err
	}
	kind, credit := withdrawalSettleKind, accounts.settlement
	if o.status == Failed {
		kind, credit = withdrawalReleaseKind, w.accountID
	}
	entry, err := ledger.NewEntry(ids.New(), kind, w.reference, ledger.Debit(accounts.inFlight, w.amount), ledger.Credit(credit, w.amount))
	if err != nil {
		return Withdrawal{}, err
	}
	posted, err := p.deps.Ledger.Post(ctx, tx, entry)
	if err != nil {
		return Withdrawal{}, err
	}
	if err := w.transition(o.status, p.deps.Clock.Now()); err != nil {
		return Withdrawal{}, err
	}
	w.failureReason, w.finalEntryID = o.reason, posted.ID()
	if o.bankID != "" {
		w.bankTransactionID = o.bankID
	}
	return w, repo.updateWithdrawal(ctx, w)
}

// TotalsOf sums deposits and paid withdrawals, for the invariant checker to compare with the bank.
func TotalsOf(ctx context.Context, db *postgres.DB) (BankTotals, error) {
	return newRepository(db.Pool()).bankTotals(ctx)
}
