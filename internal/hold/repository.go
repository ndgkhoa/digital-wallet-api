package hold

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/hold/store"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
)

type operation string

const (
	opAuthorize operation = "authorize"
	opCapture   operation = "capture"
	opRelease   operation = "release"
	opExpire    operation = "expire"
	opRefund    operation = "refund"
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

func (r *repository) insert(ctx context.Context, h Hold) error {
	err := r.q.InsertHold(ctx, store.InsertHoldParams{
		ID: h.id, Reference: h.reference, MerchantID: h.merchantID, MerchantAccountID: h.merchantAccountID,
		Amount: h.amount.Minor(), Currency: string(h.amount.Currency()), Description: h.description, Status: string(h.status),
		HoldSeconds: int64(h.holdFor / time.Second), ExpiresAt: h.expiresAt, CreatedAt: h.createdAt, UpdatedAt: h.updatedAt,
	})
	if err != nil {
		return fmt.Errorf("insert hold: %w", err)
	}
	return nil
}

func (r *repository) insertOperation(ctx context.Context, id, holdID uuid.UUID, kind operation, amount int64, entryID uuid.UUID, at time.Time) error {
	err := r.q.InsertHoldOperation(ctx, store.InsertHoldOperationParams{
		ID: id, HoldID: holdID, Kind: string(kind), Amount: amount, EntryID: entryID, CreatedAt: at,
	})
	if err != nil {
		return fmt.Errorf("insert hold operation: %w", err)
	}
	return nil
}

func (r *repository) get(ctx context.Context, id uuid.UUID) (Hold, error) {
	row, err := r.q.GetHold(ctx, id)
	return toHold(row, err)
}

// withMerchantName adds the merchant's name for the customer deciding on the payment.
func (r *repository) withMerchantName(ctx context.Context, h Hold) (Hold, error) {
	name, err := r.q.GetMerchantName(ctx, h.merchantID)
	if err != nil {
		return Hold{}, fmt.Errorf("read merchant name: %w", err)
	}
	h.merchantName = name
	return h, nil
}

func (r *repository) lock(ctx context.Context, id uuid.UUID) (Hold, error) {
	row, err := r.q.LockHold(ctx, id)
	return toHold(row, err)
}

func (r *repository) update(ctx context.Context, h Hold) error {
	params := store.UpdateHoldParams{
		Captured: h.captured, Released: h.released, Refunded: h.refunded, Status: string(h.status),
		ExpiresAt: h.expiresAt, UpdatedAt: h.updatedAt, ID: h.id,
	}
	if h.walletID != uuid.Nil {
		params.WalletID, params.AccountID, params.AuthorizedAt = &h.walletID, &h.accountID, &h.authorizedAt
	}
	err := r.q.UpdateHold(ctx, params)
	if err != nil {
		return fmt.Errorf("update hold: %w", err)
	}
	return nil
}

func (r *repository) due(ctx context.Context, now time.Time, limit int) ([]uuid.UUID, error) {
	ids, err := r.q.DueHoldIDs(ctx, now, int32(limit))
	if err != nil {
		return nil, fmt.Errorf("find expired holds: %w", err)
	}
	return ids, nil
}

func toHold(row store.Hold, err error) (Hold, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return Hold{}, ErrHoldNotFound
	}
	if err != nil {
		return Hold{}, fmt.Errorf("read hold: %w", err)
	}
	currency, err := money.ParseCurrency(row.Currency)
	if err != nil {
		return Hold{}, err
	}
	amount, err := money.New(row.Amount, currency)
	if err != nil {
		return Hold{}, err
	}
	h := Hold{
		id: row.ID, reference: row.Reference, merchantID: row.MerchantID, merchantAccountID: row.MerchantAccountID,
		amount: amount, captured: row.Captured, released: row.Released, refunded: row.Refunded, description: row.Description,
		status: Status(row.Status), holdFor: time.Duration(row.HoldSeconds) * time.Second, expiresAt: row.ExpiresAt,
		createdAt: row.CreatedAt, updatedAt: row.UpdatedAt,
	}
	if row.WalletID != nil && row.AccountID != nil && row.AuthorizedAt != nil {
		h.walletID, h.accountID, h.authorizedAt = *row.WalletID, *row.AccountID, *row.AuthorizedAt
	}
	return h, nil
}
