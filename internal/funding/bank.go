package funding

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
)

// Bank adapter errors, so funding decides without the bank's wire format.
var (
	// ErrBankUnavailable means no definite answer: it may or may not have happened.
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

// BankTotals is what crossed the bank by our books, waiting payouts included.
type BankTotals struct {
	Deposited int64
	PaidOut   int64
	Unsettled int64
}

// TotalsOf sums our side of the bank, for the invariant checker.
func TotalsOf(ctx context.Context, db *postgres.DB) (BankTotals, error) {
	return newRepository(db.Pool()).bankTotals(ctx)
}

// SettledRecord is a deposit, or a paid withdrawal, by our books.
type SettledRecord struct {
	ID                uuid.UUID
	Payout            bool
	BankTransactionID string
	Reference         string
	Amount            money.Amount
	PostedAt          time.Time
}

// Settled lists deposits and paid withdrawals in [start, end) within tx.
func Settled(ctx context.Context, tx pgx.Tx, start, end time.Time) ([]SettledRecord, error) {
	return newRepository(tx).settled(ctx, start, end)
}
