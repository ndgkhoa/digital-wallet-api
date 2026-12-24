package funding

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
)

// Errors a bank adapter returns, so funding decides without knowing the bank's wire format.
var (
	// ErrBankUnavailable means no definite answer: the request may or may not have taken effect.
	ErrBankUnavailable = errors.New("bank did not give a definite answer")
	ErrBankRejected    = errors.New("bank refused the request")
	ErrBankNotFound    = errors.New("bank has no such transaction")
)

// BankTransaction is a payout or deposit as the bank reports it.
type BankTransaction struct {
	ID            string
	Type          string
	Reference     string
	Amount        int64
	Currency      string
	Status        string
	FailureReason string
}

// PayoutOrder asks the bank to pay; the idempotency key makes a repeat pay once.
type PayoutOrder struct {
	IdempotencyKey string
	Reference      string
	AccountNumber  string
	Amount         int64
	Currency       string
}

// BankLookup is the part of the bank client that confirms a callback.
type BankLookup interface {
	Transaction(ctx context.Context, id string) (BankTransaction, error)
}

// BankPayouts is the part of the bank client that pays withdrawals out.
type BankPayouts interface {
	Payout(ctx context.Context, req PayoutOrder) (BankTransaction, error)
	PayoutByReference(ctx context.Context, reference string) (BankTransaction, error)
}

// BankTotals is what moved through the bank by our books: all deposits, succeeded withdrawals, and
// withdrawals still waiting, which the bank may already have paid.
type BankTotals struct {
	Deposited int64
	PaidOut   int64
	Unsettled int64
}

// TotalsOf sums deposits and paid withdrawals, for the invariant checker to compare with the bank.
func TotalsOf(ctx context.Context, db *postgres.DB) (BankTotals, error) {
	return newRepository(db.Pool()).bankTotals(ctx)
}

// SettledRecord is money that crossed the bank by our books: a deposit, or a withdrawal the bank paid.
type SettledRecord struct {
	ID                uuid.UUID
	Payout            bool
	BankTransactionID string
	Reference         string
	Amount            money.Amount
	PostedAt          time.Time
}

// Settled lists the deposits and paid withdrawals posted in [start, end), for reconciliation.
func Settled(ctx context.Context, db *postgres.DB, start, end time.Time) ([]SettledRecord, error) {
	return newRepository(db.Pool()).settled(ctx, start, end)
}
