package ledger

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/ledger/store"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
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

func (r *repository) insertAccount(ctx context.Context, cmd OpenAccountCommand) (*Account, error) {
	row, err := r.q.InsertAccount(ctx, store.InsertAccountParams{
		Type:          string(cmd.Type),
		Currency:      string(cmd.Currency),
		AllowNegative: cmd.AllowNegative,
	})
	if err != nil {
		return nil, fmt.Errorf("insert ledger account: %w", err)
	}
	return toAccount(row)
}

func (r *repository) account(ctx context.Context, id uuid.UUID) (*Account, error) {
	row, err := r.q.GetAccount(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("account %s: %w", id, ErrAccountNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("get ledger account %s: %w", id, err)
	}
	return toAccount(row)
}

func (r *repository) systemAccount(ctx context.Context, code SystemAccount, currency money.Currency) (*Account, error) {
	name := string(code)
	row, err := r.q.GetSystemAccount(ctx, &name, string(currency))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("system account %s %s: %w", code, currency, ErrAccountNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("get system account %s: %w", code, err)
	}
	return toAccount(row)
}

func (r *repository) lockAccounts(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]*Account, error) {
	rows, err := r.q.LockAccounts(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("lock ledger accounts: %w", err)
	}
	accounts := make(map[uuid.UUID]*Account, len(rows))
	for _, row := range rows {
		account, err := toAccount(row)
		if err != nil {
			return nil, err
		}
		accounts[account.id] = account
	}
	return accounts, nil
}

func (r *repository) insertEntry(ctx context.Context, e Entry) (time.Time, error) {
	createdAt, err := r.q.InsertEntry(ctx, store.InsertEntryParams{ID: e.id, Kind: e.kind, Reference: e.reference})
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, fmt.Errorf("%s %s: %w", e.kind, e.reference, ErrDuplicateEntry)
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("insert journal entry: %w", err)
	}
	return createdAt, nil
}

func (r *repository) insertPostings(ctx context.Context, e Entry, accounts map[uuid.UUID]*Account) error {
	params := store.InsertPostingsParams{EntryID: e.id}
	for _, p := range e.postings {
		account := accounts[p.accountID]
		balance, err := account.Balance()
		if err != nil {
			return err
		}
		params.AccountIds = append(params.AccountIds, p.accountID)
		params.Amounts = append(params.Amounts, p.Signed())
		params.Currencies = append(params.Currencies, string(p.amount.Currency()))
		params.BalancesAfter = append(params.BalancesAfter, balance.Minor())
		params.AccountVersions = append(params.AccountVersions, account.version)
	}
	if err := r.q.InsertPostings(ctx, params); err != nil {
		return fmt.Errorf("insert postings: %w", err)
	}
	return nil
}

func (r *repository) saveBalances(ctx context.Context, accounts []*Account) error {
	var params store.SaveBalancesParams
	for _, a := range accounts {
		params.Ids = append(params.Ids, a.id)
		params.Debits = append(params.Debits, a.debits.Minor())
		params.Credits = append(params.Credits, a.credits.Minor())
		params.Versions = append(params.Versions, a.version)
	}
	if err := r.q.SaveBalances(ctx, params); err != nil {
		return fmt.Errorf("save balances: %w", err)
	}
	return nil
}

// AllowReportStatements raises the statement timeout until the transaction ends.
func (r *repository) allowReportStatements(ctx context.Context) error {
	if err := r.q.AllowReportStatements(ctx); err != nil {
		return fmt.Errorf("raise statement timeout: %w", err)
	}
	return nil
}

func (r *repository) balanceMismatches(ctx context.Context) ([]uuid.UUID, error) {
	ids, err := r.q.ListBalanceMismatches(ctx)
	if err != nil {
		return nil, fmt.Errorf("list balance mismatches: %w", err)
	}
	return ids, nil
}

func (r *repository) unbalancedEntries(ctx context.Context) ([]uuid.UUID, error) {
	ids, err := r.q.ListUnbalancedEntries(ctx)
	if err != nil {
		return nil, fmt.Errorf("list unbalanced entries: %w", err)
	}
	return ids, nil
}

func (r *repository) postings(ctx context.Context, accountID uuid.UUID, before *uuid.UUID, limit int) ([]PostingLine, error) {
	rows, err := r.q.ListPostings(ctx, store.ListPostingsParams{AccountID: accountID, BeforeID: before, RowLimit: int32(limit)})
	if err != nil {
		return nil, fmt.Errorf("list postings of %s: %w", accountID, err)
	}
	lines := make([]PostingLine, len(rows))
	for i, row := range rows {
		currency, err := money.ParseCurrency(row.Currency)
		if err != nil {
			return nil, err
		}
		magnitude := row.Amount
		if magnitude < 0 {
			magnitude = -magnitude
		}
		amount, err := money.New(magnitude, currency)
		if err != nil {
			return nil, err
		}
		balanceAfter, err := money.New(row.BalanceAfter, currency)
		if err != nil {
			return nil, err
		}
		lines[i] = PostingLine{
			ID: row.ID, EntryID: row.EntryID, EntryKind: row.Kind, EntryReference: row.Reference,
			Amount: amount, Debit: row.Amount > 0, BalanceAfter: balanceAfter,
			AccountVersion: row.AccountVersion, CreatedAt: row.CreatedAt.UTC(),
		}
	}
	return lines, nil
}

func toAccount(row store.LedgerAccount) (*Account, error) {
	currency, err := money.ParseCurrency(row.Currency)
	if err != nil {
		return nil, fmt.Errorf("ledger account %s: %w", row.ID, err)
	}
	debits, err := money.New(row.Debits, currency)
	if err != nil {
		return nil, err
	}
	credits, err := money.New(row.Credits, currency)
	if err != nil {
		return nil, err
	}
	account := &Account{
		id:            row.ID,
		accountType:   AccountType(row.Type),
		allowNegative: row.AllowNegative,
		debits:        debits,
		credits:       credits,
		version:       row.Version,
	}
	if row.Code != nil {
		account.code = SystemAccount(*row.Code)
	}
	return account, nil
}
