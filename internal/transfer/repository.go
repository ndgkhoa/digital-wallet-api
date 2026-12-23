package transfer

import (
	"context"
	"errors"
	"fmt"

	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/transfer/store"
)

type repository struct {
	q *store.Queries
}

func (r *repository) WithTx(tx pgx.Tx) *repository {
	return &repository{q: r.q.WithTx(tx)}
}

func newRepository(db store.DBTX) *repository {
	return &repository{q: store.New(db)}
}

func (r *repository) insert(ctx context.Context, t Transfer) error {
	params := store.InsertTransferParams{
		ID: t.id, Reference: t.reference, SenderWalletID: t.senderWalletID, RecipientWalletID: t.recipientWalletID,
		Amount: t.amount.Minor(), Fee: t.fee.Minor(), Currency: string(t.amount.Currency()), Note: t.note,
		Status: string(t.status), CreatedAt: t.createdAt,
	}
	if t.failureCode != "" {
		params.FailureCode = &t.failureCode
	}
	if t.entryID != uuid.Nil {
		params.EntryID = &t.entryID
	}
	if err := r.q.InsertTransfer(ctx, params); err != nil {
		return fmt.Errorf("insert transfer: %w", err)
	}
	return nil
}

func (r *repository) get(ctx context.Context, id uuid.UUID) (Transfer, error) {
	row, err := r.q.GetTransfer(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Transfer{}, ErrTransferNotFound
	}
	if err != nil {
		return Transfer{}, fmt.Errorf("get transfer: %w", err)
	}
	return toTransfer(row)
}

func (r *repository) list(ctx context.Context, walletID uuid.UUID, before *uuid.UUID, limit int) ([]Transfer, error) {
	rows, err := r.q.ListTransfers(ctx, store.ListTransfersParams{WalletID: walletID, BeforeID: before, RowLimit: int32(limit)})
	if err != nil {
		return nil, fmt.Errorf("list transfers: %w", err)
	}
	transfers := make([]Transfer, len(rows))
	for i, row := range rows {
		if transfers[i], err = toTransfer(row); err != nil {
			return nil, err
		}
	}
	return transfers, nil
}

// sent sums completed transfers out of the wallet this business day and month.
func toTransfer(row store.Transfer) (Transfer, error) {
	currency, err := money.ParseCurrency(row.Currency)
	if err != nil {
		return Transfer{}, err
	}
	amount, err := money.New(row.Amount, currency)
	if err != nil {
		return Transfer{}, err
	}
	fee, err := money.New(row.Fee, currency)
	if err != nil {
		return Transfer{}, err
	}
	t := Transfer{
		id: row.ID, reference: row.Reference, senderWalletID: row.SenderWalletID, recipientWalletID: row.RecipientWalletID,
		amount: amount, fee: fee, note: row.Note, status: Status(row.Status), createdAt: row.CreatedAt.UTC(),
	}
	if row.FailureCode != nil {
		t.failureCode = *row.FailureCode
	}
	if row.EntryID != nil {
		t.entryID = *row.EntryID
	}
	return t, nil
}

func (r *repository) keyMismatches(ctx context.Context) (idempotency.Mismatches, error) {
	row, err := r.q.TransferKeyMismatches(ctx)
	if err != nil {
		return idempotency.Mismatches{}, fmt.Errorf("compare transfers with their keys: %w", err)
	}
	return idempotency.Mismatches{KeysWithoutResult: row.KeysWithoutTransfer, ResultsWithoutKey: row.TransfersWithoutKey}, nil
}
