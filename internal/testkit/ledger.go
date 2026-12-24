package testkit

import (
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
)

// Helper is what VND needs, so that it also runs inside a rapid check.
type Helper interface {
	require.TestingT
	Helper()
}

// VND is an amount of minor units in VND.
func VND(tb Helper, minor int64) money.Amount {
	tb.Helper()
	a, err := money.New(minor, money.VND)
	require.NoError(tb, err)
	return a
}

// Ledger posts entries and reads balances for tests, through the real ledger service.
type Ledger struct {
	db      *postgres.DB
	service *ledger.Service
}

func NewLedger(db *postgres.DB, service *ledger.Service) Ledger {
	return Ledger{db: db, service: service}
}

// Post books one entry of postings in its own transaction.
func (l Ledger) Post(tb testing.TB, kind string, postings ...ledger.Posting) {
	tb.Helper()
	entry, err := ledger.NewEntry(ids.New(), kind, ids.New().String(), postings...)
	require.NoError(tb, err)
	require.NoError(tb, l.db.InTx(tb.Context(), func(tx pgx.Tx) error {
		_, err := l.service.Post(tb.Context(), tx, entry)
		return err
	}))
}

// Deposit credits account with minor units from the bank, as a settled deposit would.
func (l Ledger) Deposit(tb testing.TB, account uuid.UUID, minor int64) {
	tb.Helper()
	bank := l.SystemAccountID(tb, ledger.Shard(ledger.BankSettlement, account))
	l.Post(tb, "deposit", ledger.Debit(bank, VND(tb, minor)), ledger.Credit(account, VND(tb, minor)))
}

func (l Ledger) SystemAccountID(tb testing.TB, code ledger.SystemAccount) uuid.UUID {
	tb.Helper()
	id, err := l.service.SystemAccountID(tb.Context(), code, money.VND)
	require.NoError(tb, err)
	return id
}

// Balance is the account's balance in minor units.
func (l Ledger) Balance(tb testing.TB, account uuid.UUID) int64 {
	tb.Helper()
	a, err := l.service.Account(tb.Context(), account)
	require.NoError(tb, err)
	balance, err := a.Balance()
	require.NoError(tb, err)
	return balance.Minor()
}

// RequireConsistent fails the test unless every ledger invariant holds.
func (l Ledger) RequireConsistent(tb testing.TB) {
	tb.Helper()
	report, err := l.service.Verify(tb.Context())
	require.NoError(tb, err)
	require.True(tb, report.OK(), "%+v", report)
}
