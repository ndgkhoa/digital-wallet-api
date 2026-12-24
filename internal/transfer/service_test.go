package transfer_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/limits"
	"github.com/ndgkhoa/digital-wallet-api/internal/sample"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
	"github.com/ndgkhoa/digital-wallet-api/internal/transfer"
)

func TestSend_MovesAmountAndFeeInOneEntry(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice, bob := f.user(t, "0912345678", 1_000_000), f.user(t, "0987654321", 0)
	revenue := f.books.SystemAccountID(t, ledger.FeeRevenue(alice.wallet.AccountID))

	result, err := f.transfers.Send(t.Context(), send(t, alice, bob, 333_333, newKey()))

	require.NoError(t, err)
	require.False(t, result.Replayed)
	got := result.Transfer
	require.Equal(t, transfer.Completed, got.Status())
	require.Equal(t, int64(1_667), got.Fee().Minor())
	require.Regexp(t, `^TRF-[A-Z2-7]{10}$`, got.Reference())
	require.Equal(t, start, got.CreatedAt())
	require.Equal(t, int64(1_000_000-333_333-1_667), f.books.Balance(t, alice.wallet.AccountID))
	require.Equal(t, int64(333_333), f.books.Balance(t, bob.wallet.AccountID))
	require.Equal(t, int64(1_667), f.books.Balance(t, revenue))
	require.Equal(t, 1, f.events(t))
	f.books.RequireConsistent(t)
}

func TestSend_ToAMerchantPaysOneOfItsReceiptAccounts(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice := f.user(t, "0912345678", 1_000_000)
	profile, err := f.identity.RegisterMerchant(t.Context(), identity.RegisterCommand{
		PhoneNumber: "0902000001", FullName: sample.Get().TestData.MerchantName, Password: password, PrivacyPolicyVersion: sample.Get().PrivacyPolicyVersion,
	}, "spiffe://wallet/merchant/shop")
	require.NoError(t, err)
	shop, err := f.identity.WalletOf(t.Context(), profile.UserID)
	require.NoError(t, err)
	receipts, err := f.identity.ReceiptAccounts(t.Context(), shop.AccountID)
	require.NoError(t, err)

	result, err := f.transfers.Send(t.Context(), send(t, alice, user{phone: "0902000001"}, 100_000, newKey()))

	require.NoError(t, err)
	require.Zero(t, f.books.Balance(t, shop.AccountID))
	require.Equal(t, int64(100_000), f.books.Balance(t, receipts.For(shop.AccountID, result.Transfer.ID())))
	f.books.RequireConsistent(t)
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
	require.Equal(t, int64(100_000), f.books.Balance(t, bob.wallet.AccountID))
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

	require.Equal(t, int64(50_000), f.books.Balance(t, alice.wallet.AccountID))
	list, _, err := f.transfers.List(t.Context(), alice.id, nil, 10)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, transfer.Rejected, list[0].Status())
	require.Equal(t, "insufficient_funds", list[0].FailureCode())
	received, _, err := f.transfers.List(t.Context(), bob.id, nil, 10)
	require.NoError(t, err)
	require.Empty(t, received)
	require.Zero(t, f.events(t), "a rejection records no event")
	f.books.RequireConsistent(t)
}

func TestSend_Rejects(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice, bob := f.user(t, "0912345678", 1_000_000), f.user(t, "0987654321", 0)
	tests := []struct {
		name    string
		change  func(*transfer.SendCommand)
		wantErr error
	}{
		{name: "zero amount", change: func(c *transfer.SendCommand) { c.Amount = testkit.VND(t, 0) }, wantErr: transfer.ErrAmountOutOfRange},
		{name: "short key", change: func(c *transfer.SendCommand) { c.IdempotencyKey = "short" }, wantErr: transfer.ErrIdempotencyKey},
		{name: "long note", change: func(c *transfer.SendCommand) { c.Note = string(make([]rune, 141)) }, wantErr: transfer.ErrNoteTooLong},
		{name: "to self", change: func(c *transfer.SendCommand) { c.Recipient = identity.WalletRef{PhoneNumber: alice.phone} }, wantErr: transfer.ErrSameWallet},
		{name: "unknown phone", change: func(c *transfer.SendCommand) { c.Recipient = identity.WalletRef{PhoneNumber: "0933333333"} }, wantErr: identity.ErrWalletNotFound},
		{name: "above per transfer limit", change: func(c *transfer.SendCommand) { c.Amount = testkit.VND(t, 20_000_001) }, wantErr: limits.ErrExceeded},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := send(t, alice, bob, 1_000, newKey())
			tt.change(&cmd)

			_, err := f.transfers.Send(t.Context(), cmd)

			require.ErrorIs(t, err, tt.wantErr)
			require.Equal(t, int64(1_000_000), f.books.Balance(t, alice.wallet.AccountID))
		})
	}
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
	_, err = f.transfers.Send(t.Context(), cmd)
	require.ErrorIs(t, err, identity.ErrUserNotFound, "a retry is checked again, not told the key is in use")
}

func TestKeyMismatches_NoneAfterSendsReplaysAndRejections(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice, bob := f.user(t, "0912345678", 1_000_000), f.user(t, "0987654321", 0)
	key := newKey()
	_, err := f.transfers.Send(t.Context(), send(t, alice, bob, 100_000, key))
	require.NoError(t, err)
	_, err = f.transfers.Send(t.Context(), send(t, alice, bob, 100_000, key))
	require.NoError(t, err)
	_, err = f.transfers.Send(t.Context(), send(t, bob, alice, 900_000, newKey()))
	require.ErrorIs(t, err, ledger.ErrInsufficientFunds)

	got, err := transfer.KeyMismatches(t.Context(), f.db)

	require.NoError(t, err)
	require.Equal(t, idempotency.Mismatches{}, got)
}
