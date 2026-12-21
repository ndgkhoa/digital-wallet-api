package transfer

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/transfer/store"
)

type repository struct {
	q *store.Queries
}

func newRepository(db store.DBTX) *repository {
	return &repository{q: store.New(db)}
}

func (r *repository) WithTx(tx pgx.Tx) *repository {
	return &repository{q: r.q.WithTx(tx)}
}

func (r *repository) insert(ctx context.Context, t Transfer) error {
	params := store.InsertTransferParams{
		ID: t.ID, Reference: t.Reference, SenderWalletID: t.SenderWalletID, RecipientWalletID: t.RecipientWalletID,
		Amount: t.Amount.Minor(), Fee: t.Fee.Minor(), Currency: string(t.Amount.Currency()), Note: t.Note,
		Status: string(t.Status), CreatedAt: t.CreatedAt,
	}
	if t.FailureCode != "" {
		params.FailureCode = &t.FailureCode
	}
	if t.EntryID != uuid.Nil {
		params.EntryID = &t.EntryID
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

// sent sums completed transfers out of the wallet since the start of the business day and month.
func (r *repository) sent(ctx context.Context, walletID uuid.UUID, dayStart, monthStart, until time.Time) (int64, int64, error) {
	row, err := r.q.SumSent(ctx, store.SumSentParams{DayStart: dayStart, WalletID: walletID, MonthStart: monthStart, Until: until})
	if err != nil {
		return 0, 0, fmt.Errorf("sum transfers sent: %w", err)
	}
	return row.Day, row.Month, nil
}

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
		ID: row.ID, Reference: row.Reference, SenderWalletID: row.SenderWalletID, RecipientWalletID: row.RecipientWalletID,
		Amount: amount, Fee: fee, Note: row.Note, Status: Status(row.Status), CreatedAt: row.CreatedAt.UTC(),
	}
	if row.FailureCode != nil {
		t.FailureCode = *row.FailureCode
	}
	if row.EntryID != nil {
		t.EntryID = *row.EntryID
	}
	return t, nil
}
