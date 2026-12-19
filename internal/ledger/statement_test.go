package ledger_test

import (
	"testing"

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
