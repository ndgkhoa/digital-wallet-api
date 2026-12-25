package transfer_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/jobs"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
	"github.com/ndgkhoa/digital-wallet-api/internal/transfer"
)

func TestSend_FailedWriteMovesNothingAndFreesTheKey(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		table string
	}{
		{name: "transfer row", table: "transfers"},
		{name: "completed event", table: "river_job"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			alice, bob := f.user(t, "0912345678", 1_000_000), f.user(t, "0987654321", 0)
			f.database.FailOn(t, "INSERT", tt.table)
			cmd := send(t, alice, bob, 1_000, newKey())

			_, err := f.transfers.Send(t.Context(), cmd)

			require.ErrorContains(t, err, "injected failure")
			require.Equal(t, int64(1_000_000), f.books.Balance(t, alice.wallet.AccountID), "the posting rolled back")
			f.books.RequireConsistent(t)
			f.database.Heal(t, tt.table)
			f.requireKeyFree(t, cmd)
		})
	}
}

func TestSend_RejectionThatCannotBeRecordedFreesTheKey(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice, bob := f.user(t, "0912345678", 0), f.user(t, "0987654321", 0)
	f.database.FailOn(t, "INSERT", "transfers")
	cmd := send(t, alice, bob, 1_000, newKey())

	_, err := f.transfers.Send(t.Context(), cmd)

	require.ErrorIs(t, err, ledger.ErrInsufficientFunds)
	require.ErrorContains(t, err, "record rejected transfer")
	f.database.Heal(t, "transfers")
	f.books.Post(t, "deposit", ledger.Debit(f.books.SystemAccountID(t, ledger.Shard(ledger.BankSettlement, alice.wallet.AccountID)), testkit.VND(t, 10_000)), ledger.Credit(alice.wallet.AccountID, testkit.VND(t, 10_000)))
	f.requireKeyFree(t, cmd)
}

func TestSend_ReportsEachFailedStepAndMovesNothing(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, privilege, table, wantErr string
	}{
		{name: "fee account unreadable", privilege: "SELECT", table: "ledger_accounts", wantErr: "ledger"},
		{name: "key outcome unwritable", privilege: "UPDATE (result_id)", table: "idempotency_keys", wantErr: "finish idempotency key"},
		{name: "sent amounts unreadable", privilege: "SELECT", table: "wallet_outgoing", wantErr: "sum money sent"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			alice, bob := f.user(t, "0912345678", 100_000), f.user(t, "0987654321", 0)
			f.database.AsOwner(t, "REVOKE "+tt.privilege+" ON "+tt.table+" FROM wallet_app")
			cmd := send(t, alice, bob, 1_000, newKey())

			_, err := f.transfers.Send(t.Context(), cmd)

			require.ErrorContains(t, err, tt.wantErr)
			f.database.AsOwner(t, "GRANT "+tt.privilege+" ON "+tt.table+" TO wallet_app")
			require.Equal(t, int64(100_000), f.books.Balance(t, alice.wallet.AccountID))
			require.Zero(t, f.events(t))
			f.requireKeyFree(t, cmd)
		})
	}
}

func TestSend_ReplayReportsAnUnreadableResult(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice, bob := f.user(t, "0912345678", 100_000), f.user(t, "0987654321", 0)
	cmd := send(t, alice, bob, 1_000, newKey())
	_, err := f.transfers.Send(t.Context(), cmd)
	require.NoError(t, err)
	f.database.AsOwner(t, "REVOKE SELECT ON transfers FROM wallet_app")

	_, err = f.transfers.Send(t.Context(), cmd)

	require.ErrorContains(t, err, "get transfer")
}

func TestSend_ToAWalletID(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice, bob := f.user(t, "0912345678", 100_000), f.user(t, "0987654321", 0)
	cmd := send(t, alice, bob, 1_000, newKey())
	cmd.Recipient = identity.WalletRef{ID: bob.wallet.ID}

	result, err := f.transfers.Send(t.Context(), cmd)

	require.NoError(t, err)
	require.Equal(t, bob.wallet.ID, result.Transfer.RecipientWalletID())
}

func TestList_PagesNewestFirst(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice, bob := f.user(t, "0912345678", 100_000), f.user(t, "0987654321", 0)
	var sent []transfer.Transfer
	for range 3 {
		result, err := f.transfers.Send(t.Context(), send(t, alice, bob, 1_000, newKey()))
		require.NoError(t, err)
		sent = append(sent, result.Transfer)
	}

	first, more, err := f.transfers.List(t.Context(), alice.id, nil, 2)

	require.NoError(t, err)
	require.True(t, more)
	require.Equal(t, []transfer.Transfer{sent[2], sent[1]}, first)
	last := first[1].ID()
	rest, more, err := f.transfers.List(t.Context(), alice.id, &last, 2)
	require.NoError(t, err)
	require.False(t, more)
	require.Equal(t, []transfer.Transfer{sent[0]}, rest)
	_, _, err = f.transfers.List(t.Context(), alice.id, nil, 101)
	require.ErrorContains(t, err, "page size")
}

func TestService_ReportsUnreadableTables(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice, bob := f.user(t, "0912345678", 100_000), f.user(t, "0987654321", 0)
	result, err := f.transfers.Send(t.Context(), send(t, alice, bob, 1_000, newKey()))
	require.NoError(t, err)

	f.database.AsOwner(t, "REVOKE SELECT ON transfers FROM wallet_app")
	_, getErr := f.transfers.Get(t.Context(), alice.id, result.Transfer.ID())
	_, _, listErr := f.transfers.List(t.Context(), alice.id, nil, 10)
	f.database.AsOwner(t, "REVOKE SELECT ON wallets FROM wallet_app")
	_, walletErr := f.transfers.Get(t.Context(), alice.id, ids.New())

	require.ErrorContains(t, getErr, "get transfer")
	require.ErrorContains(t, listErr, "list transfers")
	require.ErrorContains(t, walletErr, "get wallet")
}

func TestNewService_Rejects(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	deps := transfer.Deps{DB: f.db, Ledger: f.ledger, Identity: f.identity, Keys: f.keys, Clock: f.clock}

	_, missingEvents := transfer.NewService(transfer.Config{}, deps)
	deps.Events = jobs.NewEvents(nil)
	_, missingLimits := transfer.NewService(transfer.Config{}, deps)

	require.ErrorContains(t, missingEvents, "needs a database")
	require.ErrorContains(t, missingLimits, "needs limits")
}
