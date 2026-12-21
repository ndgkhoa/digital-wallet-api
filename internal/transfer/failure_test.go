package transfer_test

import (
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/jobs"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/transfer"
)

func TestSend_FailedWriteMovesNothingAndFreesTheKey(t *testing.T) {
	t.Parallel()
	for _, table := range []string{"transfers", "river_job"} {
		t.Run(table, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			alice, bob := f.user(t, "0912345678", 1_000_000), f.user(t, "0987654321", 0)
			f.failInserts(t, table)
			cmd := send(t, alice, bob, 1_000, newKey())

			_, err := f.transfers.Send(t.Context(), cmd)

			require.ErrorContains(t, err, "injected failure")
			require.Equal(t, int64(1_000_000), f.balance(t, alice.wallet.AccountID), "the posting rolled back")
			_, err = f.keys.Claim(t.Context(), idempotency.Request{UserID: alice.id, Key: cmd.IdempotencyKey, Operation: "transfer", Fingerprint: transfer.Fingerprint(cmd)})
			require.NoError(t, err, "the key was released for a retry")
			f.requireLedgerConsistent(t)
		})
	}
}

func TestSend_RejectionThatCannotBeRecordedFreesTheKey(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice, bob := f.user(t, "0912345678", 0), f.user(t, "0987654321", 0)
	f.failInserts(t, "transfers")
	cmd := send(t, alice, bob, 1_000, newKey())

	_, err := f.transfers.Send(t.Context(), cmd)

	require.ErrorIs(t, err, ledger.ErrInsufficientFunds)
	require.ErrorContains(t, err, "record rejected transfer")
	_, err = f.keys.Claim(t.Context(), idempotency.Request{UserID: alice.id, Key: cmd.IdempotencyKey, Operation: "transfer", Fingerprint: transfer.Fingerprint(cmd)})
	require.NoError(t, err, "a retry gets a fresh attempt instead of a stored answer")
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

func TestNewService_Rejects(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	deps := transfer.Deps{DB: f.db, Ledger: f.ledger, Identity: f.identity, Keys: f.keys, Events: nil, Clock: f.clock}
	_, err := transfer.NewService(transfer.Config{}, deps)
	require.ErrorContains(t, err, "needs a database")
	deps.Events = jobs.NewEvents(nil)
	_, err = transfer.NewService(transfer.Config{}, deps)
	require.ErrorContains(t, err, "business calendar")
}

func TestSend_ReplayOfAnUnknownStoredCodeFails(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice, bob := f.user(t, "0912345678", 100_000), f.user(t, "0987654321", 0)
	cmd := send(t, alice, bob, 1_000, newKey())
	claim, err := f.keys.Claim(t.Context(), idempotency.Request{UserID: alice.id, Key: cmd.IdempotencyKey, Operation: "transfer", Fingerprint: transfer.Fingerprint(cmd)})
	require.NoError(t, err)
	require.NoError(t, f.db.InTx(t.Context(), func(tx pgx.Tx) error {
		return f.keys.Finish(t.Context(), tx, *claim.Lease, idempotency.Outcome{ErrorCode: "retired_code"})
	}))

	_, err = f.transfers.Send(t.Context(), cmd)

	require.ErrorContains(t, err, `stored rejection "retired_code" is unknown`)
}

func TestService_ReportsUnreadableTransfers(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice, bob := f.user(t, "0912345678", 100_000), f.user(t, "0987654321", 0)
	result, err := f.transfers.Send(t.Context(), send(t, alice, bob, 1_000, newKey()))
	require.NoError(t, err)
	f.revoke(t, "SELECT", "transfers")

	_, err = f.transfers.Get(t.Context(), alice.id, result.Transfer.ID())
	require.ErrorContains(t, err, "get transfer")
	_, _, err = f.transfers.List(t.Context(), alice.id, nil, 10)
	require.ErrorContains(t, err, "list transfers")
	cmd := send(t, alice, bob, 1_000, newKey())
	_, err = f.transfers.Send(t.Context(), cmd)
	require.ErrorContains(t, err, "sum transfers sent")
	_, err = f.keys.Claim(t.Context(), idempotency.Request{UserID: alice.id, Key: cmd.IdempotencyKey, Operation: "transfer", Fingerprint: transfer.Fingerprint(cmd)})
	require.NoError(t, err, "the key was released")
}

func TestService_ReportsAMissingWallet(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.revoke(t, "SELECT", "wallets")

	_, err := f.transfers.Get(t.Context(), ids.New(), ids.New())
	require.ErrorContains(t, err, "get wallet")
	_, _, err = f.transfers.List(t.Context(), ids.New(), nil, 10)
	require.ErrorContains(t, err, "get wallet")
}

func TestSend_ReportsEachFailedStepAndMovesNothing(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		privilege, table, want string
	}{
		{"SELECT", "ledger_accounts", "ledger"},
		{"UPDATE (result_id)", "idempotency_keys", "finish idempotency key"},
	} {
		t.Run(tt.table, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			alice, bob := f.user(t, "0912345678", 100_000), f.user(t, "0987654321", 0)
			f.revoke(t, tt.privilege, tt.table)

			_, err := f.transfers.Send(t.Context(), send(t, alice, bob, 1_000, newKey()))

			require.ErrorContains(t, err, tt.want)
			require.Equal(t, 0, f.events(t))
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
	f.revoke(t, "SELECT", "transfers")

	_, err = f.transfers.Send(t.Context(), cmd)

	require.ErrorContains(t, err, "get transfer")
}
