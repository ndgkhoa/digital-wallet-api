package transfer

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// CompletedEvent is recorded in the transfer's transaction, so it exists iff money moved.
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

// Events records events in the caller's transaction; delivery follows the commit.
type Events interface {
	TransferCompleted(ctx context.Context, tx pgx.Tx, event CompletedEvent) error
}

func (t Transfer) completedEvent() CompletedEvent {
	return CompletedEvent{
		TransferID: t.id, Reference: t.reference, SenderWalletID: t.senderWalletID, RecipientWalletID: t.recipientWalletID,
		Amount: t.amount.Minor(), Fee: t.fee.Minor(), Currency: string(t.amount.Currency()), CreatedAt: t.createdAt,
	}
}
