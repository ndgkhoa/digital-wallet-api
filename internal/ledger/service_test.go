package ledger_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
)

func TestService_SystemAccountsExist(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	codes := []ledger.SystemAccount{ledger.DepositsInFlight, ledger.Suspense}
	codes = append(codes, ledger.ShardsOf(ledger.Holds)...)
	codes = append(codes, ledger.FeeRevenueAccounts()...)
	codes = append(codes, ledger.ShardsOf(ledger.BankSettlement)...)
	codes = append(codes, ledger.ShardsOf(ledger.WithdrawalsInFlight)...)
	for _, code := range codes {
		t.Run(string(code), func(t *testing.T) {
			t.Parallel()

			account, err := f.ledger.SystemAccount(t.Context(), code, money.VND)

			require.NoError(t, err)
			require.Equal(t, code, account.Code())
			require.True(t, account.AllowsNegative())
		})
	}
}

func TestService_Post(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	sender, receiver := f.wallet(t, 1_000), f.wallet(t, 0)
	fees := f.system(t, ledger.FeeRevenueAccounts()[0])
	entry, err := ledger.NewEntry(ids.New(), "transfer", "transfer-1",
		ledger.Debit(sender, vnd(t, 101)), ledger.Credit(receiver, vnd(t, 100)), ledger.Credit(fees, vnd(t, 1)))
	require.NoError(t, err)

	posted, err := f.post(t.Context(), entry)

	require.NoError(t, err)
	require.False(t, posted.CreatedAt().IsZero())
	require.Equal(t, int64(899), f.balance(t, sender))
	require.Equal(t, int64(100), f.balance(t, receiver))
	require.Equal(t, int64(1), f.balance(t, fees))
	f.requireConsistent(t)
}

func TestPost_InsufficientFundsChangesNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	sender, receiver := f.wallet(t, 100), f.wallet(t, 0)
	tooMuch, err := ledger.NewEntry(ids.New(), "transfer", "transfer-1",
		ledger.Debit(sender, vnd(t, 101)), ledger.Credit(receiver, vnd(t, 101)))
	require.NoError(t, err)

	_, err = f.post(t.Context(), tooMuch)

	require.ErrorIs(t, err, ledger.ErrInsufficientFunds)
	require.Equal(t, int64(100), f.balance(t, sender))
	require.Equal(t, int64(0), f.balance(t, receiver))
	enough, err := ledger.NewEntry(ids.New(), "transfer", "transfer-1",
		ledger.Debit(sender, vnd(t, 100)), ledger.Credit(receiver, vnd(t, 100)))
	require.NoError(t, err)
	_, err = f.post(t.Context(), enough)
	require.NoError(t, err, "a rejected entry must not keep its reference")
	f.requireConsistent(t)
}

func TestPost_SameReferenceTwice(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	sender, receiver := f.wallet(t, 1_000), f.wallet(t, 0)
	entry := func() ledger.Entry {
		e, err := ledger.NewEntry(ids.New(), "transfer", "transfer-1",
			ledger.Debit(sender, vnd(t, 100)), ledger.Credit(receiver, vnd(t, 100)))
		require.NoError(t, err)
		return e
	}
	_, err := f.post(t.Context(), entry())
	require.NoError(t, err)

	_, err = f.post(t.Context(), entry())

	require.ErrorIs(t, err, ledger.ErrDuplicateEntry)
	require.Equal(t, int64(900), f.balance(t, sender))
}

func TestPost_UnknownAccount(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	entry, err := ledger.NewEntry(ids.New(), "transfer", "transfer-1",
		ledger.Debit(f.wallet(t, 100), vnd(t, 1)), ledger.Credit(ids.New(), vnd(t, 1)))
	require.NoError(t, err)

	_, err = f.post(t.Context(), entry)

	require.ErrorIs(t, err, ledger.ErrAccountNotFound)
}

func TestPost_RequiresNewEntry(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	_, err := f.post(t.Context(), ledger.Entry{})

	require.ErrorIs(t, err, ledger.ErrInvalidEntry)
}

func TestOpenAccount_RejectsUnknownType(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	_, err := f.ledger.OpenAccount(t.Context(), nil, ledger.OpenAccountCommand{Type: "equity", Currency: money.VND})

	require.ErrorIs(t, err, ledger.ErrInvalidAccount)
}
