package transfer_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/limits"
	"github.com/ndgkhoa/digital-wallet-api/internal/sample"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
	"github.com/ndgkhoa/digital-wallet-api/internal/transfer"
)

func TestQuote_ShowsTheRecipientFeeAndTotalAndMovesNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice, bob := f.user(t, "0912345678", 1_000_000), f.user(t, "0987654321", 0)

	q, err := f.transfers.Quote(t.Context(), transfer.QuoteCommand{
		SenderID: alice.id, Recipient: identity.WalletRef{PhoneNumber: "0987654321"}, Amount: testkit.VND(t, 333_333),
	})

	require.NoError(t, err)
	require.Equal(t, bob.wallet.ID, q.RecipientWalletID)
	require.Equal(t, sample.Get().TestData.CustomerName, q.RecipientName)
	require.Equal(t, int64(333_333), q.Amount.Minor())
	require.Equal(t, int64(1_667), q.Fee.Minor())
	require.Equal(t, int64(335_000), q.Total.Minor())
	require.Equal(t, int64(1_000_000), f.books.Balance(t, alice.wallet.AccountID))
	require.Zero(t, f.events(t))
}

func TestQuote_RefusesWhatSendWouldRefuseUpFront(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice := f.user(t, "0912345678", 1_000_000)
	bob := f.user(t, "0987654321", 0)
	quote := func(phone string, amount int64) error {
		_, err := f.transfers.Quote(t.Context(), transfer.QuoteCommand{
			SenderID: alice.id, Recipient: identity.WalletRef{PhoneNumber: phone}, Amount: testkit.VND(t, amount),
		})
		return err
	}

	require.ErrorIs(t, quote("0399999999", 10_000), identity.ErrWalletNotFound)
	require.ErrorIs(t, quote("0912345678", 10_000), transfer.ErrSameWallet)
	require.ErrorIs(t, quote("0987654321", 20_000_001), limits.ErrExceeded)
	_, err := f.transfers.Quote(t.Context(), transfer.QuoteCommand{SenderID: alice.id, Recipient: identity.WalletRef{ID: bob.wallet.ID}})
	require.ErrorIs(t, err, transfer.ErrAmountOutOfRange)
}
