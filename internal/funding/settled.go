package funding

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
)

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
