package transfer_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/transfer"
)

func TestSend_MovesAmountAndFeeInOneEntry(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice, bob := f.user(t, "0912345678", 1_000_000), f.user(t, "0987654321", 0)
	revenue := f.system(t, ledger.FeeRevenue(alice.wallet.AccountID))

	result, err := f.transfers.Send(t.Context(), send(t, alice, bob, 333_333, newKey()))

	require.NoError(t, err)
	require.False(t, result.Replayed)
	got := result.Transfer
	require.Equal(t, transfer.Completed, got.Status())
	require.Equal(t, int64(1_667), got.Fee().Minor())
	require.Regexp(t, `^TRF-[A-Z2-7]{10}$`, got.Reference())
	require.Equal(t, start, got.CreatedAt())
	require.Equal(t, int64(1_000_000-333_333-1_667), f.balance(t, alice.wallet.AccountID))
	require.Equal(t, int64(333_333), f.balance(t, bob.wallet.AccountID))
	require.Equal(t, int64(1_667), f.balance(t, revenue))
	require.Equal(t, 1, f.events(t))
	f.requireLedgerConsistent(t)
}

func TestSend_SameKeyReplaysTheFirstResult(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice, bob := f.user(t, "0912345678", 1_000_000), f.user(t, "0987654321", 0)
	key := newKey()

	first, err := f.transfers.Send(t.Context(), send(t, alice, bob, 100_000, key))
	require.NoError(t, err)
	again, err := f.transfers.Send(t.Context(), send(t, alice, bob, 100_000, key))
	require.NoError(t, err)

	require.True(t, again.Replayed)
	require.Equal(t, first.Transfer, again.Transfer)
	require.Equal(t, int64(100_000), f.balance(t, bob.wallet.AccountID))
	require.Equal(t, 1, f.events(t), "a replay records no second event")
	_, err = f.transfers.Send(t.Context(), send(t, alice, bob, 200_000, key))
	require.ErrorIs(t, err, idempotency.ErrReused)
}

func TestSend_RecordsAndReplaysARejection(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice, bob := f.user(t, "0912345678", 50_000), f.user(t, "0987654321", 0)
	key := newKey()

	_, err := f.transfers.Send(t.Context(), send(t, alice, bob, 50_000, key))
	require.ErrorIs(t, err, ledger.ErrInsufficientFunds)
	_, err = f.transfers.Send(t.Context(), send(t, alice, bob, 50_000, key))
	require.ErrorIs(t, err, ledger.ErrInsufficientFunds)

	require.Equal(t, int64(50_000), f.balance(t, alice.wallet.AccountID))
	list, _, err := f.transfers.List(t.Context(), alice.id, nil, 10)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, transfer.Rejected, list[0].Status())
	require.Equal(t, "insufficient_funds", list[0].FailureCode())
	received, _, err := f.transfers.List(t.Context(), bob.id, nil, 10)
	require.NoError(t, err)
	require.Empty(t, received)
	require.Zero(t, f.events(t), "a rejection records no event")
	f.requireLedgerConsistent(t)
}

func TestSend_Rejects(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice, bob := f.user(t, "0912345678", 1_000_000), f.user(t, "0987654321", 0)
	cases := []struct {
		name string
		cmd  func() transfer.SendCommand
		want error
	}{
		{"zero amount", func() transfer.SendCommand { return send(t, alice, bob, 0, newKey()) }, transfer.ErrAmountOutOfRange},
		{"short key", func() transfer.SendCommand { return send(t, alice, bob, 1_000, "short") }, transfer.ErrIdempotencyKey},
		{"long note", func() transfer.SendCommand {
			c := send(t, alice, bob, 1_000, newKey())
			c.Note = string(make([]rune, 141))
			return c
		}, transfer.ErrNoteTooLong},
		{"to self", func() transfer.SendCommand { return send(t, alice, alice, 1_000, newKey()) }, transfer.ErrSameWallet},
		{"unknown phone", func() transfer.SendCommand {
			c := send(t, alice, bob, 1_000, newKey())
			c.Recipient = identity.WalletRef{PhoneNumber: "0933333333"}
			return c
		}, identity.ErrWalletNotFound},
		{"above per transfer limit", func() transfer.SendCommand { return send(t, alice, bob, 20_000_001, newKey()) }, transfer.ErrLimitExceeded},
	}
	for _, tt := range cases {
		_, err := f.transfers.Send(t.Context(), tt.cmd())
		require.ErrorIs(t, err, tt.want, tt.name)
	}
	require.Equal(t, int64(1_000_000), f.balance(t, alice.wallet.AccountID))
}

func TestSend_FrozenWallet(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice, bob := f.user(t, "0912345678", 1_000_000), f.user(t, "0987654321", 0)
	_, err := f.db.Pool().Exec(t.Context(), "UPDATE wallets SET status = 'frozen' WHERE id = $1", bob.wallet.ID)
	require.NoError(t, err)

	_, err = f.transfers.Send(t.Context(), send(t, alice, bob, 1_000, newKey()))

	require.ErrorIs(t, err, transfer.ErrWalletFrozen)
}

func TestSend_WrongPINLeavesTheKeyFree(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice, bob := f.user(t, "0912345678", 1_000_000), f.user(t, "0987654321", 0)
	cmd := send(t, alice, bob, 1_000, newKey())
	cmd.PIN = "000111"

	_, err := f.transfers.Send(t.Context(), cmd)
	var incorrect *identity.PINIncorrectError
	require.ErrorAs(t, err, &incorrect)

	cmd.PIN = pin
	result, err := f.transfers.Send(t.Context(), cmd)
	require.NoError(t, err)
	require.False(t, result.Replayed)
}

func TestSend_KeyHeldByACrashedRequestIsFreedByItsLease(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice, bob := f.user(t, "0912345678", 1_000_000), f.user(t, "0987654321", 0)
	cmd := send(t, alice, bob, 1_000, newKey())
	crashed := transfer.Fingerprint(cmd)
	_, err := f.keys.Claim(t.Context(), idempotency.Request{UserID: alice.id, Key: cmd.IdempotencyKey, Operation: "transfer", Fingerprint: crashed})
	require.NoError(t, err)

	_, err = f.transfers.Send(t.Context(), cmd)
	require.ErrorIs(t, err, idempotency.ErrInProgress)

	f.clock.Advance(leaseTTL)
	result, err := f.transfers.Send(t.Context(), cmd)
	require.NoError(t, err)
	require.Equal(t, transfer.Completed, result.Transfer.Status())
}

func TestGet_OnlyThePartiesSeeATransfer(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice, bob, carol := f.user(t, "0912345678", 1_000_000), f.user(t, "0987654321", 0), f.user(t, "0933333333", 0)
	result, err := f.transfers.Send(t.Context(), send(t, alice, bob, 1_000, newKey()))
	require.NoError(t, err)

	for _, u := range []user{alice, bob} {
		got, err := f.transfers.Get(t.Context(), u.id, result.Transfer.ID())
		require.NoError(t, err)
		require.Equal(t, result.Transfer, got)
	}
	_, err = f.transfers.Get(t.Context(), carol.id, result.Transfer.ID())
	require.ErrorIs(t, err, transfer.ErrTransferNotFound)
}

func TestSend_ClosedSenderIsUnauthenticatedAndLeavesTheKeyFree(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice, bob := f.user(t, "0912345678", 0), f.user(t, "0987654321", 0)
	actor := identity.Actor{UserID: alice.id, Role: identity.RoleCustomer}
	require.NoError(t, f.identity.Close(t.Context(), actor, identity.CloseCommand{Password: password}))
	cmd := send(t, alice, bob, 1_000, newKey())

	_, err := f.transfers.Send(t.Context(), cmd)

	require.ErrorIs(t, err, identity.ErrUserNotFound)
	_, err = f.keys.Claim(t.Context(), idempotency.Request{UserID: alice.id, Key: cmd.IdempotencyKey, Operation: "transfer", Fingerprint: transfer.Fingerprint(cmd)})
	require.NoError(t, err, "nothing was claimed")
}
