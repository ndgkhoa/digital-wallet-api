package transfer

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// CompletedEvent is recorded in the transfer's own transaction, so it exists exactly when the money moved.
type CompletedEvent struct {
	TransferID        uuid.UUID
	Reference         string
	SenderWalletID    uuid.UUID
	RecipientWalletID uuid.UUID
	Amount            int64
	Fee               int64
	Currency          string
	CreatedAt         time.Time
}

// Events records domain events in the caller's transaction; delivery happens after commit.
type Events interface {
	TransferCompleted(ctx context.Context, tx pgx.Tx, event CompletedEvent) error
}

func (t Transfer) completedEvent() CompletedEvent {
	return CompletedEvent{
		TransferID: t.ID, Reference: t.Reference, SenderWalletID: t.SenderWalletID, RecipientWalletID: t.RecipientWalletID,
		Amount: t.Amount.Minor(), Fee: t.Fee.Minor(), Currency: string(t.Amount.Currency()), CreatedAt: t.CreatedAt,
	}
}
