package hold_test

import (
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/hold"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
)

// paymentsTo authorizes n payments of amount, each from a new customer, to one merchant.
func (f fixture) paymentsTo(tb testing.TB, shop identity.Merchant, n int, amount int64) []hold.Hold {
	tb.Helper()
	holds := make([]hold.Hold, n)
	for i := range holds {
		wallet := f.customer(tb, fmt.Sprintf("09030%05d", i), 1_000_000)
		result, err := f.authorize(tb, authorize(tb, shop, wallet, amount))
		require.NoError(tb, err)
		holds[i] = result.Hold
	}
	return holds
}

func TestCapture_PaysIntoReceiptAccountsThatARefundSweepsBack(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	shop := f.merchant(t, "0902000001", "spiffe://wallet/merchant/shop")
	holds := f.paymentsTo(t, shop, 6, 100_000)
	for _, h := range holds {
		_, err := f.holds.Capture(t.Context(), change(t, shop, h, 100_000))
		require.NoError(t, err)
	}
	require.Zero(t, f.books.Balance(t, shop.Wallet.AccountID), "captures pay the receipt accounts")
	require.Equal(t, int64(600_000), f.merchantBalance(t, shop))

	_, err := f.holds.Refund(t.Context(), change(t, shop, holds[0], 100_000))

	require.NoError(t, err)
	require.Equal(t, int64(500_000), f.books.Balance(t, shop.Wallet.AccountID), "the refund swept every receipt account")
	require.Equal(t, int64(500_000), f.merchantBalance(t, shop))
	f.books.RequireConsistent(t)
}

func TestCaptureAndRefund_ConcurrentlyKeepTheBooks(t *testing.T) {
	t.Parallel()
	const payments = 12
	f := newFixture(t)
	shop := f.merchant(t, "0902000001", "spiffe://wallet/merchant/shop")
	holds := f.paymentsTo(t, shop, payments, 100_000)
	for _, h := range holds[:payments/2] {
		_, err := f.holds.Capture(t.Context(), change(t, shop, h, 100_000))
		require.NoError(t, err)
	}
	captures, refunds := make([]hold.ChangeCommand, 0, payments/2), make([]hold.ChangeCommand, 0, payments/2)
	for i, h := range holds {
		if i < payments/2 {
			refunds = append(refunds, change(t, shop, h, 100_000))
		} else {
			captures = append(captures, change(t, shop, h, 100_000))
		}
	}

	errs := make(chan error, payments)
	var wg sync.WaitGroup
	for i := range payments / 2 {
		wg.Go(func() {
			_, err := f.holds.Capture(t.Context(), captures[i])
			errs <- err
		})
		wg.Go(func() {
			_, err := f.holds.Refund(t.Context(), refunds[i])
			errs <- err
		})
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		require.NoError(t, err)
	}
	require.Equal(t, int64(payments/2*100_000), f.merchantBalance(t, shop))
	f.books.RequireConsistent(t)
}
