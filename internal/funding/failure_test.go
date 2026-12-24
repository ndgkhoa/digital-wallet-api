package funding_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/banksim"
	"github.com/ndgkhoa/digital-wallet-api/internal/funding"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
)

func TestDeposits_ReportsUnwritableTables(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wallet := f.wallet(t, "0901000001")
	f.database.FailOn(t, "INSERT", "deposit_references")
	f.database.FailOn(t, "INSERT", "bank_callbacks")

	_, referenceErr := f.deposits.Reference(t.Context(), wallet.ID)
	_, callbackErr := f.inbox.Record(t.Context(), callback("payout.succeeded", "PO1"))

	require.ErrorContains(t, referenceErr, "insert deposit reference")
	require.ErrorContains(t, callbackErr, "insert bank callback")
}

func TestDeposits_ReportsUnreadableTables(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wallet := f.wallet(t, "0901000001")
	received := f.bank.Deposit(f.reference(t, wallet), 100_000, "VND", banksim.Faults{})

	f.database.AsOwner(t, "REVOKE SELECT ON deposits FROM wallet_app")
	_, depositErr := f.deposits.Confirm(t.Context(), received.ID)
	f.database.AsOwner(t, "GRANT SELECT ON deposits TO wallet_app")
	f.database.AsOwner(t, "REVOKE SELECT ON deposit_references FROM wallet_app")
	_, lookupErr := f.deposits.Confirm(t.Context(), received.ID)
	f.database.AsOwner(t, "GRANT SELECT ON deposit_references TO wallet_app")
	f.database.AsOwner(t, "REVOKE SELECT ON wallets FROM wallet_app")
	_, walletErr := f.deposits.Confirm(t.Context(), received.ID)

	require.ErrorContains(t, depositErr, "read deposit")
	require.ErrorContains(t, lookupErr, "find deposit reference")
	require.ErrorContains(t, walletErr, "get wallet")
	require.Zero(t, f.books.Balance(t, wallet.AccountID), "nothing was credited while the tables were unreadable")
}

func TestWithdraw_ReportsEachFailedStepAndMovesNothing(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		table string
	}{
		{name: "hold entry", table: "postings"},
		{name: "withdrawal row", table: "withdrawals"},
		{name: "payout job", table: "river_job"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			c := f.customer(t, "0901000001", 1_000_000)
			cmd := withdraw(t, c, 300_000, ids.New().String())
			f.database.FailOn(t, "INSERT", tt.table)

			_, failed := f.withdrawals.Withdraw(t.Context(), cmd)
			f.database.Heal(t, tt.table)
			retried, err := f.withdrawals.Withdraw(t.Context(), cmd)

			require.ErrorContains(t, failed, "injected failure")
			require.NoError(t, err, "the failure released the key for a retry")
			require.False(t, retried.Replayed)
			require.Equal(t, int64(700_000), f.books.Balance(t, c.wallet.AccountID), "only the retry moved money")
			f.books.RequireConsistent(t)
		})
	}
}

func TestWithdraw_WrongPINHoldsNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.customer(t, "0901000001", 1_000_000)
	cmd := withdraw(t, c, 300_000, ids.New().String())
	cmd.PIN = "111111"

	_, err := f.withdrawals.Withdraw(t.Context(), cmd)

	require.ErrorAs(t, err, new(*identity.PINIncorrectError))
	require.Equal(t, int64(1_000_000), f.books.Balance(t, c.wallet.AccountID))
}

func TestNewWithdrawals_Rejects(t *testing.T) {
	t.Parallel()

	_, noDeps := funding.NewWithdrawals(funding.WithdrawalsConfig{}, funding.WithdrawalsDeps{})
	_, noPayoutDeps := funding.NewPayouts(funding.PayoutsDeps{})

	require.ErrorContains(t, noDeps, "withdrawals need")
	require.ErrorContains(t, noPayoutDeps, "payouts need")
}

func TestWithdrawals_ReportUnreadableTables(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c, w := f.requested(t)
	payout := callback("payout.succeeded", "PO1")
	payout.Reference = w.Reference()

	f.database.AsOwner(t, "REVOKE SELECT ON withdrawals FROM wallet_app")
	_, getErr := f.withdrawals.Get(t.Context(), c.id, w.ID())
	_, advanceErr := f.payouts.Advance(t.Context(), w.ID())
	_, callbackErr := f.inbox.Record(t.Context(), payout)

	require.ErrorContains(t, getErr, "read withdrawal")
	require.ErrorContains(t, advanceErr, "read withdrawal")
	require.ErrorContains(t, callbackErr, "find withdrawal")
	require.Zero(t, f.bankCalls.Load())
}
