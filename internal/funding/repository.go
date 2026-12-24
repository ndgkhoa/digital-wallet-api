package funding

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"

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

func (r *repository) insertWithdrawal(ctx context.Context, w Withdrawal) error {
	err := r.q.InsertWithdrawal(ctx, store.InsertWithdrawalParams{
		ID: w.id, Reference: w.reference, WalletID: w.walletID, AccountID: w.accountID, Amount: w.amount.Minor(),
		Currency: string(w.amount.Currency()), BankAccountKeyID: w.bankAccount.keyID, BankAccountCiphertext: w.bankAccount.ciphertext,
		BankAccountLast4: w.bankAccount.last4, BankAccountHmac: w.bankAccount.lookup, Status: string(w.status),
		HoldEntryID: w.holdEntryID, CreatedAt: w.createdAt, UpdatedAt: w.updatedAt,
	})
	if err != nil {
		return fmt.Errorf("insert withdrawal: %w", err)
	}
	return nil
}

func (r *repository) withdrawal(ctx context.Context, id uuid.UUID) (Withdrawal, error) {
	row, err := r.q.GetWithdrawal(ctx, id)
	return toWithdrawal(row, err)
}

func (r *repository) lockWithdrawal(ctx context.Context, id uuid.UUID) (Withdrawal, error) {
	row, err := r.q.LockWithdrawal(ctx, id)
	return toWithdrawal(row, err)
}

func (r *repository) withdrawalByReference(ctx context.Context, reference string) (uuid.UUID, error) {
	id, err := r.q.WithdrawalIDByReference(ctx, reference)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrWithdrawalNotFound
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("find withdrawal: %w", err)
	}
	return id, nil
}

func (r *repository) updateWithdrawal(ctx context.Context, w Withdrawal) error {
	params := store.UpdateWithdrawalParams{ID: w.id, Status: string(w.status), UpdatedAt: w.updatedAt}
	if w.failureReason != "" {
		params.FailureReason = &w.failureReason
	}
	if w.bankTransactionID != "" {
		params.BankTransactionID = &w.bankTransactionID
	}
	if w.finalEntryID != uuid.Nil {
		params.FinalEntryID = &w.finalEntryID
	}
	if err := r.q.UpdateWithdrawal(ctx, params); err != nil {
		return fmt.Errorf("update withdrawal: %w", err)
	}
	return nil
}

func toWithdrawal(row store.Withdrawal, err error) (Withdrawal, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return Withdrawal{}, ErrWithdrawalNotFound
	}
	if err != nil {
		return Withdrawal{}, fmt.Errorf("read withdrawal: %w", err)
	}
	currency, err := money.ParseCurrency(row.Currency)
	if err != nil {
		return Withdrawal{}, err
	}
	amount, err := money.New(row.Amount, currency)
	if err != nil {
		return Withdrawal{}, err
	}
	w := Withdrawal{
		id: row.ID, reference: row.Reference, walletID: row.WalletID, accountID: row.AccountID, amount: amount,
		bankAccount: sealedAccount{
			keyID: row.BankAccountKeyID, ciphertext: row.BankAccountCiphertext, last4: row.BankAccountLast4, lookup: row.BankAccountHmac,
		},
		status: WithdrawalStatus(row.Status), holdEntryID: row.HoldEntryID, createdAt: row.CreatedAt, updatedAt: row.UpdatedAt,
	}
	if row.FailureReason != nil {
		w.failureReason = *row.FailureReason
	}
	if row.BankTransactionID != nil {
		w.bankTransactionID = *row.BankTransactionID
	}
	if row.FinalEntryID != nil {
		w.finalEntryID = *row.FinalEntryID
	}
	return w, nil
}

func (r *repository) failed(ctx context.Context) (int64, error) {
	n, err := r.q.FailedWithdrawals(ctx)
	if err != nil {
		return 0, fmt.Errorf("count failed withdrawals: %w", err)
	}
	return n, nil
}

func (r *repository) unsettled(ctx context.Context) ([]Unsettled, error) {
	rows, err := r.q.UnsettledWithdrawals(ctx)
	if err != nil {
		return nil, fmt.Errorf("count unsettled withdrawals: %w", err)
	}
	out := make([]Unsettled, len(rows))
	for i, row := range rows {
		out[i] = Unsettled{Status: WithdrawalStatus(row.Status), Count: row.Count, Oldest: row.Oldest}
	}
	return out, nil
}

func (r *repository) keyMismatches(ctx context.Context) (idempotency.Mismatches, error) {
	row, err := r.q.WithdrawalKeyMismatches(ctx)
	if err != nil {
		return idempotency.Mismatches{}, fmt.Errorf("compare withdrawals with their keys: %w", err)
	}
	return idempotency.Mismatches{KeysWithoutResult: row.KeysWithoutWithdrawal, ResultsWithoutKey: row.WithdrawalsWithoutKey}, nil
}

func (r *repository) bankTotals(ctx context.Context) (BankTotals, error) {
	row, err := r.q.BankTotals(ctx)
	if err != nil {
		return BankTotals{}, fmt.Errorf("total what moved through the bank: %w", err)
	}
	return BankTotals{Deposited: row.Deposited, PaidOut: row.PaidOut, Unsettled: row.Unsettled}, nil
}

func (r *repository) settled(ctx context.Context, start, end time.Time) ([]SettledRecord, error) {
	rows, err := r.q.SettledRecords(ctx, start, end)
	if err != nil {
		return nil, fmt.Errorf("read settled records: %w", err)
	}
	out := make([]SettledRecord, len(rows))
	for i, row := range rows {
		currency, err := money.ParseCurrency(row.Currency)
		if err != nil {
			return nil, err
		}
		amount, err := money.New(row.Amount, currency)
		if err != nil {
			return nil, err
		}
		out[i] = SettledRecord{
			ID: row.ID, Payout: row.Direction == "payout", BankTransactionID: row.BankTransactionID,
			Reference: row.Reference, Amount: amount, PostedAt: row.PostedAt,
		}
	}
	return out, nil
}
