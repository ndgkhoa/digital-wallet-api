package funding_test

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDeposits_ReportsUnwritableTables(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wallet := f.wallet(t, "0901000001")
	f.failInserts(t, "deposit_references")
	f.failInserts(t, "bank_callbacks")

	_, referenceErr := f.deposits.Reference(t.Context(), wallet.ID)
	_, callbackErr := f.inbox.Record(t.Context(), callback("payout.succeeded", "PO1"))

	require.ErrorContains(t, referenceErr, "insert deposit reference")
	require.ErrorContains(t, callbackErr, "insert bank callback")
}

func TestDeposits_ReportsUnreadableTables(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wallet := f.wallet(t, "0901000001")
	received := f.bank.Deposit(f.reference(t, wallet), 100_000, "VND", false)

	f.asOwner(t, "REVOKE SELECT ON deposits FROM wallet_app")
	_, depositErr := f.deposits.Confirm(t.Context(), received.ID)
	f.asOwner(t, "GRANT SELECT ON deposits TO wallet_app")
	f.asOwner(t, "REVOKE SELECT ON deposit_references FROM wallet_app")
	_, lookupErr := f.deposits.Confirm(t.Context(), received.ID)
	f.asOwner(t, "GRANT SELECT ON deposit_references TO wallet_app")
	f.asOwner(t, "REVOKE SELECT ON wallets FROM wallet_app")
	_, walletErr := f.deposits.Confirm(t.Context(), received.ID)

	require.ErrorContains(t, depositErr, "read deposit")
	require.ErrorContains(t, lookupErr, "find deposit reference")
	require.ErrorContains(t, walletErr, "get wallet")
	require.Zero(t, f.balance(t, wallet.AccountID), "nothing was credited while the tables were unreadable")
}
