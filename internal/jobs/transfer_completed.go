package jobs

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/ndgkhoa/digital-wallet-api/internal/transfer"
)

// TransferCompletedArgs is the transfer.completed event; its kind and fields never change once released.
type TransferCompletedArgs struct {
	TransferID        uuid.UUID `json:"transfer_id"`
	Reference         string    `json:"reference"`
	SenderWalletID    uuid.UUID `json:"sender_wallet_id"`
	RecipientWalletID uuid.UUID `json:"recipient_wallet_id"`
	Amount            int64     `json:"amount"`
	Fee               int64     `json:"fee"`
	Currency          string    `json:"currency"`
	CreatedAt         time.Time `json:"created_at"`
}

func (TransferCompletedArgs) Kind() string { return "transfer.completed" }

// TransferCompletedWorker is where subscribers of the event plug in; webhook delivery is the first.
type TransferCompletedWorker struct {
	river.WorkerDefaults[TransferCompletedArgs]
}

func (w *TransferCompletedWorker) Work(context.Context, *river.Job[TransferCompletedArgs]) error {
	return nil
}

// Events implements transfer.Events with River, inserting in the transfer's transaction.
type Events struct {
	client *river.Client[pgx.Tx]
}

func NewEvents(client *river.Client[pgx.Tx]) *Events {
	return &Events{client: client}
}

func (e *Events) TransferCompleted(ctx context.Context, tx pgx.Tx, event transfer.CompletedEvent) error {
	_, err := e.client.InsertTx(ctx, tx, TransferCompletedArgs(event), nil)
	if err != nil {
		return fmt.Errorf("insert transfer.completed: %w", err)
	}
	return nil
}
