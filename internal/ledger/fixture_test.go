package ledger_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

type fixture struct {
	database testkit.Database
	db       *postgres.DB
	ledger   *ledger.Service
}

func newFixture(tb testing.TB) fixture {
	tb.Helper()
	database := testkit.Postgres(tb)
	db := database.Connect(tb)
	service, err := ledger.NewService(ledger.Deps{DB: db})
	require.NoError(tb, err)
	return fixture{database: database, db: db, ledger: service}
}

func (f fixture) post(ctx context.Context, entry ledger.Entry) (ledger.Entry, error) {
	var posted ledger.Entry
	err := f.db.InTx(ctx, func(tx pgx.Tx) error {
		var err error
		posted, err = f.ledger.Post(ctx, tx, entry)
		return err
	})
	return posted, err
}

func (f fixture) wallet(tb testing.TB, balance int64) uuid.UUID {
	tb.Helper()
	ctx := tb.Context()
	var account *ledger.Account
	err := f.db.InTx(ctx, func(tx pgx.Tx) error {
		var err error
		account, err = f.ledger.OpenAccount(ctx, tx, ledger.OpenAccountCommand{Type: ledger.Liability, Currency: money.VND})
		return err
	})
	require.NoError(tb, err)
	if balance > 0 {
		f.mustPost(tb, "deposit", ledger.Debit(f.system(tb, ledger.BankSettlement), vnd(tb, balance)),
			ledger.Credit(account.ID(), vnd(tb, balance)))
	}
	return account.ID()
}

func (f fixture) mustPost(tb testing.TB, kind string, postings ...ledger.Posting) ledger.Entry {
	tb.Helper()
	entry, err := ledger.NewEntry(ids.New(), kind, ids.New().String(), postings...)
	require.NoError(tb, err)
	posted, err := f.post(tb.Context(), entry)
	require.NoError(tb, err)
	return posted
}

func (f fixture) system(tb testing.TB, code ledger.SystemAccount) uuid.UUID {
	tb.Helper()
	account, err := f.ledger.SystemAccount(tb.Context(), code, money.VND)
	require.NoError(tb, err)
	return account.ID()
}

func (f fixture) balance(tb testing.TB, id uuid.UUID) int64 {
	tb.Helper()
	account, err := f.ledger.Account(tb.Context(), id)
	require.NoError(tb, err)
	balance, err := account.Balance()
	require.NoError(tb, err)
	return balance.Minor()
}

func (f fixture) requireConsistent(tb testing.TB) {
	tb.Helper()
	report, err := f.ledger.Verify(tb.Context())
	require.NoError(tb, err)
	require.True(tb, report.OK(), "ledger inconsistent: %+v", report)
}
