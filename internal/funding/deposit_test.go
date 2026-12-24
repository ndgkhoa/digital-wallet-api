package funding_test

import (
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/bank"
	"github.com/ndgkhoa/digital-wallet-api/internal/banksim"
	"github.com/ndgkhoa/digital-wallet-api/internal/funding"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
)

func TestDeposits_ReferenceIsMadeOnceAndKept(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wallet := f.wallet(t, "0901000001")

	first := f.reference(t, wallet)
	again := f.reference(t, wallet)

	require.Regexp(t, `^DEP-[A-Z2-7]{10}$`, first)
	require.Equal(t, first, again)
	require.NotEqual(t, first, f.reference(t, f.wallet(t, "0901000002")))
}

func TestDepositsConfirm_CreditsTheWalletOnce(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wallet := f.wallet(t, "0901000001")
	received := f.bank.Deposit(f.reference(t, wallet), 500_000, "VND", banksim.Faults{})

	first, err := f.deposits.Confirm(t.Context(), received.ID)
	require.NoError(t, err)
	again, err := f.deposits.Confirm(t.Context(), received.ID)
	require.NoError(t, err)

	require.Equal(t, funding.Credited, first.Status())
	require.Equal(t, wallet.ID, first.WalletID())
	require.Equal(t, received.ID, first.BankTransactionID())
	require.Equal(t, received.Reference, first.Reference())
	require.Equal(t, start, first.CreatedAt())
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM journal_entries WHERE id = $1 AND kind = 'deposit' AND reference = $2", first.EntryID(), received.ID))
	require.Equal(t, first.ID(), again.ID())
	require.Equal(t, int64(500_000), f.books.Balance(t, wallet.AccountID))
	require.Equal(t, int64(500_000), f.total(t, ledger.BankSettlement))
	f.books.RequireConsistent(t)
}

func TestDepositsConfirm_CreditsTheBankAmountNotTheCallback(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wallet := f.wallet(t, "0901000001")
	received := f.bank.Deposit(f.reference(t, wallet), 500_000, "VND", banksim.Faults{WrongAmount: true})

	deposit, err := f.deposits.Confirm(t.Context(), received.ID)

	require.NoError(t, err)
	require.Equal(t, int64(500_001), deposit.Amount().Minor(), "the bank's record is the truth")
	require.Equal(t, int64(500_001), f.books.Balance(t, wallet.AccountID))
}

func TestDepositsConfirm_HoldsUnmatchedMoneyInSuspense(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		reference func(t *testing.T, f fixture) string
	}{
		{name: "unknown reference", reference: func(*testing.T, fixture) string { return "DEP-AAAAAAAAAA" }},
		{name: "no reference", reference: func(*testing.T, fixture) string { return "" }},
		{name: "frozen wallet", reference: func(t *testing.T, f fixture) string {
			t.Helper()
			return f.walletWithStatus(t, "frozen")
		}},
		{name: "closed wallet", reference: func(t *testing.T, f fixture) string {
			t.Helper()
			return f.walletWithStatus(t, "closed")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			received := f.bank.Deposit(tt.reference(t, f), 300_000, "VND", banksim.Faults{})

			deposit, err := f.deposits.Confirm(t.Context(), received.ID)

			require.NoError(t, err)
			require.Equal(t, funding.Suspense, deposit.Status())
			require.Equal(t, int64(300_000), f.books.Balance(t, f.books.SystemAccountID(t, ledger.Suspense)))
			f.books.RequireConsistent(t)
		})
	}
}

func TestDepositsConfirm_RefusesWhatTheBankDoesNotConfirm(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		id   func(f fixture) string
	}{
		{name: "unknown to the bank", id: func(fixture) string { return "DP-FORGED" }},
		{name: "no amount", id: func(f fixture) string {
			return f.bank.Deposit("DEP-AAAAAAAAAA", 0, "VND", banksim.Faults{}).ID
		}},
		{name: "a currency the ledger does not hold", id: func(f fixture) string {
			return f.bank.Deposit("DEP-AAAAAAAAAA", 100, "USD", banksim.Faults{}).ID
		}},
		{name: "a payout, not a deposit", id: func(f fixture) string {
			payout, _ := f.bank.Payout("key-1", "WDR-1", "0123456789", 100_000, "VND", banksim.Faults{})
			return payout.ID
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)

			_, err := f.deposits.Confirm(t.Context(), tt.id(f))

			require.ErrorIs(t, err, funding.ErrNotADeposit)
			require.Zero(t, f.count(t, "SELECT count(*) FROM deposits"))
		})
	}
}

func TestDepositsConfirm_BankDownCreditsNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	down := httptest.NewServer(nil)
	down.Close()
	deposits := f.newDeposits(t, newBankClient(t, down.URL))

	_, err := deposits.Confirm(t.Context(), "DP1")

	require.ErrorIs(t, err, bank.ErrUnavailable)
	require.Zero(t, f.count(t, "SELECT count(*) FROM deposits"))
}

func TestDepositsConfirm_ConcurrentConfirmationsCreditOnce(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wallet := f.wallet(t, "0901000001")
	received := f.bank.Deposit(f.reference(t, wallet), 200_000, "VND", banksim.Faults{})
	const workers = 8

	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for range workers {
		wg.Go(func() {
			_, err := f.deposits.Confirm(t.Context(), received.ID)
			errs <- err
		})
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		require.NoError(t, err)
	}
	require.Equal(t, int64(200_000), f.books.Balance(t, wallet.AccountID))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM deposits"))
	f.books.RequireConsistent(t)
}

// walletWithStatus returns the deposit reference of a wallet moved to status.
func (f fixture) walletWithStatus(tb testing.TB, status string) string {
	tb.Helper()
	wallet := f.wallet(tb, "0901000009")
	reference := f.reference(tb, wallet)
	f.database.AsOwner(tb, "UPDATE wallets SET status = $1 WHERE id = $2", status, wallet.ID)
	return reference
}

func TestDepositsConfirm_FailedWriteLeavesNoPostingAndCanBeRetried(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wallet := f.wallet(t, "0901000001")
	received := f.bank.Deposit(f.reference(t, wallet), 100_000, "VND", banksim.Faults{})
	f.database.FailOn(t, "INSERT", "deposits")

	_, failed := f.deposits.Confirm(t.Context(), received.ID)
	f.database.Heal(t, "deposits")
	retried, err := f.deposits.Confirm(t.Context(), received.ID)

	require.ErrorContains(t, failed, "injected failure")
	require.NoError(t, err)
	require.Equal(t, funding.Credited, retried.Status())
	require.Equal(t, int64(100_000), f.books.Balance(t, wallet.AccountID), "the failed attempt posted nothing")
	f.books.RequireConsistent(t)
}

func TestDepositsConfirm_CreditsAReferenceWrittenAsBanksPassItOn(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wallet := f.wallet(t, "0901000001")
	reference := f.reference(t, wallet)
	written := "NGUYEN VAN A chuyen tien " + strings.ToLower(strings.ReplaceAll(reference, "-", "")) + " nap vi"
	received := f.bank.Deposit(written, 500_000, "VND", banksim.Faults{})

	deposit, err := f.deposits.Confirm(t.Context(), received.ID)

	require.NoError(t, err)
	require.Equal(t, funding.Credited, deposit.Status())
	require.Equal(t, reference, deposit.Reference())
	require.Equal(t, int64(500_000), f.books.Balance(t, wallet.AccountID))
	f.books.RequireConsistent(t)
}
