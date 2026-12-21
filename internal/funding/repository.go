package funding

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/funding/store"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
)

var (
	errNoDeposit   = errors.New("no deposit for that bank transaction")
	errNoReference = errors.New("no wallet has that deposit reference")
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

func (r *repository) insertReference(ctx context.Context, walletID uuid.UUID, reference string, at time.Time) error {
	err := r.q.InsertDepositReference(ctx, store.InsertDepositReferenceParams{WalletID: walletID, Reference: reference, CreatedAt: at})
	if err != nil {
		return fmt.Errorf("insert deposit reference: %w", err)
	}
	return nil
}

func (r *repository) reference(ctx context.Context, walletID uuid.UUID) (string, error) {
	reference, err := r.q.DepositReferenceByWallet(ctx, walletID)
	if err != nil {
		return "", fmt.Errorf("read deposit reference: %w", err)
	}
	return reference, nil
}

func (r *repository) walletByReference(ctx context.Context, reference string) (uuid.UUID, error) {
	walletID, err := r.q.WalletIDByDepositReference(ctx, reference)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, errNoReference
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("find deposit reference: %w", err)
	}
	return walletID, nil
}

// insertCallback reports false for a callback already stored.
func (r *repository) insertCallback(ctx context.Context, cb Callback, at time.Time, id uuid.UUID) (bool, error) {
	_, err := r.q.InsertBankCallback(ctx, store.InsertBankCallbackParams{
		ID: id, BankTransactionID: cb.BankTransactionID, EventType: cb.EventType, Payload: cb.Payload, ReceivedAt: at,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("insert bank callback: %w", err)
	}
	return true, nil
}

func (r *repository) depositByBank(ctx context.Context, bankTransactionID string) (Deposit, error) {
	row, err := r.q.DepositByBankTransaction(ctx, bankTransactionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Deposit{}, errNoDeposit
	}
	if err != nil {
		return Deposit{}, fmt.Errorf("read deposit: %w", err)
	}
	currency, err := money.ParseCurrency(row.Currency)
	if err != nil {
		return Deposit{}, err
	}
	amount, err := money.New(row.Amount, currency)
	if err != nil {
		return Deposit{}, err
	}
	d := Deposit{
		id: row.ID, bankTransactionID: row.BankTransactionID, reference: row.Reference, amount: amount,
		status: DepositStatus(row.Status), entryID: row.EntryID, createdAt: row.CreatedAt,
	}
	if row.WalletID != nil {
		d.walletID = *row.WalletID
	}
	return d, nil
}

func (r *repository) insertDeposit(ctx context.Context, d Deposit) error {
	params := store.InsertDepositParams{
		ID: d.id, BankTransactionID: d.bankTransactionID, Reference: d.reference, Amount: d.amount.Minor(),
		Currency: string(d.amount.Currency()), Status: string(d.status), EntryID: d.entryID, CreatedAt: d.createdAt,
	}
	if d.walletID != uuid.Nil {
		params.WalletID = &d.walletID
	}
	if err := r.q.InsertDeposit(ctx, params); err != nil {
		return fmt.Errorf("insert deposit: %w", err)
	}
	return nil
}
