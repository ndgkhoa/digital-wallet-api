package ledger_test

import (
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
)

func TestPostings_PagesNewestFirst(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wallet := f.wallet(t, 0)
	bank := f.system(t, ledger.BankSettlement)
	for _, amount := range []int64{100, 200, 300} {
		f.mustPost(t, "deposit", ledger.Debit(bank, vnd(t, amount)), ledger.Credit(wallet, vnd(t, amount)))
	}

	first, more, err := f.ledger.Postings(t.Context(), ledger.Page{AccountID: wallet, Limit: 2})
	require.NoError(t, err)
	require.True(t, more)
	require.Len(t, first, 2)
	require.Equal(t, int64(300), first[0].Amount.Minor())
	require.False(t, first[0].Debit)
	require.Equal(t, int64(600), first[0].BalanceAfter.Minor())
	require.Equal(t, int64(3), first[0].AccountVersion)
	require.Equal(t, "deposit", first[0].EntryKind)

	last := first[1].ID
	rest, more, err := f.ledger.Postings(t.Context(), ledger.Page{AccountID: wallet, Before: &last, Limit: 2})
	require.NoError(t, err)
	require.False(t, more)
	require.Len(t, rest, 1)
	require.Equal(t, int64(100), rest[0].BalanceAfter.Minor())
}

func TestPostings_Rejects(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, _, err := f.ledger.Postings(t.Context(), ledger.Page{AccountID: ids.New(), Limit: 10})
	require.ErrorIs(t, err, ledger.ErrAccountNotFound)
	_, _, err = f.ledger.Postings(t.Context(), ledger.Page{AccountID: f.wallet(t, 0), Limit: 101})
	require.ErrorContains(t, err, "page size")
}

func TestLockAccounts_ReturnsEachOrFails(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a, b := f.wallet(t, 100), f.wallet(t, 0)

	require.NoError(t, f.db.InTx(t.Context(), func(tx pgx.Tx) error {
		locked, err := f.ledger.LockAccounts(t.Context(), tx, b, a)
		require.NoError(t, err)
		require.Len(t, locked, 2)
		require.Equal(t, int64(100), mustBalance(t, locked[a]))
		_, err = f.ledger.LockAccounts(t.Context(), tx, a, ids.New())
		require.ErrorIs(t, err, ledger.ErrAccountNotFound)
		return nil
	}))
}

func mustBalance(tb testing.TB, account *ledger.Account) int64 {
	tb.Helper()
	balance, err := account.Balance()
	require.NoError(tb, err)
	return balance.Minor()
}

func TestFeeRevenue_SpreadsKeysOverEveryShard(t *testing.T) {
	t.Parallel()
	seen := map[ledger.SystemAccount]int{}
	for range 2_000 {
		seen[ledger.FeeRevenue(ids.New())]++
	}
	require.Len(t, seen, ledger.FeeRevenueShards)
	for _, code := range ledger.FeeRevenueAccounts() {
		require.Positive(t, seen[code], code)
	}
	key := ids.New()
	key[15] = 0x13
	require.Equal(t, ledger.SystemAccount("fee_revenue_03"), ledger.FeeRevenue(key), "the key's last byte picks the account")
}
