package hold_test

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/hold"
	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/limits"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/sample"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

func TestAuthorize_HoldsTheMoney(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	wallet, shop, h := f.authorized(t, 300_000)

	require.Equal(t, hold.Authorized, h.Status())
	require.Regexp(t, `^PAY-[A-Z2-7]{10}$`, h.Reference())
	require.Equal(t, start.Add(hold.DefaultTTL), h.ExpiresAt(), "the hold's time starts at approval")
	require.Equal(t, sample.Get().TestData.MerchantName, h.MerchantName())
	require.Equal(t, int64(700_000), f.books.Balance(t, wallet.AccountID))
	require.Equal(t, int64(300_000), f.books.Balance(t, f.books.SystemAccountID(t, ledger.Shard(ledger.Holds, wallet.AccountID))))
	require.Zero(t, f.merchantBalance(t, shop))
	f.books.RequireConsistent(t)
}

func TestAuthorize_SameKeyReplaysTheFirstResult(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wallet := f.customer(t, "0901000001", 1_000_000)
	shop := f.merchant(t, "0902000001", "spiffe://wallet/merchant/shop")
	cmd := authorize(t, shop, wallet, 100_000)

	first, err := f.authorize(t, cmd)
	require.NoError(t, err)
	again, err := f.authorize(t, cmd)
	require.NoError(t, err)
	cmd.Create.Amount = testkit.VND(t, 200_000)
	_, reused := f.authorize(t, cmd)

	require.True(t, again.Replayed)
	require.Equal(t, first.Hold.ID(), again.Hold.ID())
	require.ErrorIs(t, reused, idempotency.ErrReused)
	require.Equal(t, int64(900_000), f.books.Balance(t, wallet.AccountID))
}

func TestAuthorize_Rejects(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		amount  int64
		status  string
		wantErr error
	}{
		{name: "more than the balance", amount: 2_000_000, wantErr: ledger.ErrInsufficientFunds},
		{name: "above the per transaction limit", amount: 20_000_001, wantErr: limits.ErrExceeded},
		{name: "frozen wallet", amount: 100_000, status: "frozen", wantErr: hold.ErrWalletFrozen},
		{name: "closed wallet", amount: 100_000, status: "closed", wantErr: identity.ErrWalletNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			wallet := f.customer(t, "0901000001", 1_000_000)
			shop := f.merchant(t, "0902000001", "spiffe://wallet/merchant/shop")
			f.database.AsOwner(t, "UPDATE wallets SET status = coalesce(nullif($1, ''), status) WHERE id = $2", tt.status, wallet.ID)
			cmd := authorize(t, shop, wallet, tt.amount)

			_, err := f.authorize(t, cmd)
			_, replayed := f.authorize(t, cmd)

			require.ErrorIs(t, err, tt.wantErr)
			require.ErrorIs(t, replayed, tt.wantErr, "the rejection is stored with the key")
			require.Zero(t, f.entries(t))
		})
	}
}

func TestCreate_RefusesBadInput(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wallet := f.customer(t, "0901000001", 1_000_000)
	shop := f.merchant(t, "0902000001", "spiffe://wallet/merchant/shop")
	tests := []struct {
		name    string
		change  func(*hold.CreateCommand)
		wantErr error
	}{
		{name: "short key", change: func(c *hold.CreateCommand) { c.IdempotencyKey = "short" }, wantErr: idempotency.ErrInvalidKey},
		{name: "zero amount", change: func(c *hold.CreateCommand) { c.Amount = testkit.VND(t, 0) }, wantErr: hold.ErrAmountOutOfRange},
		{name: "long description", change: func(c *hold.CreateCommand) { c.Description = string(make([]rune, 141)) }, wantErr: hold.ErrInvalidDescription},
		{name: "markup in the description", change: func(c *hold.CreateCommand) { c.Description = "<script>" }, wantErr: hold.ErrInvalidDescription},
		{name: "expiry too short", change: func(c *hold.CreateCommand) { c.ExpiresIn = time.Second }, wantErr: hold.ErrExpiryOutOfRange},
		{name: "expiry too long", change: func(c *hold.CreateCommand) { c.ExpiresIn = 8 * 24 * time.Hour }, wantErr: hold.ErrExpiryOutOfRange},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := authorize(t, shop, wallet, 100_000).Create
			tt.change(&cmd)

			_, err := f.holds.Create(t.Context(), cmd)

			require.ErrorIs(t, err, tt.wantErr)
		})
	}
}

// QC 12: a partial capture moves only what was taken; the rest returns on release.
func TestCapture_PartlyThenReleaseTheRest(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wallet, shop, h := f.authorized(t, 300_000)

	captured, err := f.holds.Capture(t.Context(), change(t, shop, h, 120_000))
	require.NoError(t, err)
	released, err := f.holds.Release(t.Context(), change(t, shop, h, 0))
	require.NoError(t, err)

	require.Equal(t, hold.Authorized, captured.Hold.Status())
	require.Equal(t, hold.Released, released.Hold.Status())
	require.Equal(t, int64(120_000), released.Hold.Captured())
	require.Equal(t, int64(180_000), released.Hold.Released())
	require.Equal(t, int64(880_000), f.books.Balance(t, wallet.AccountID))
	require.Equal(t, int64(120_000), f.merchantBalance(t, shop))
	f.requireHoldsEmpty(t)
	f.books.RequireConsistent(t)
}

// The phase's success criteria: each of these fails and posts nothing.
func TestHold_RefusesWhatTheStateDoesNotAllow(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		first   func(f fixture, shop identity.Merchant, h hold.Hold) error
		then    func(f fixture, shop identity.Merchant, h hold.Hold) error
		wantErr error
	}{
		{
			name: "capture after release",
			first: func(f fixture, shop identity.Merchant, h hold.Hold) error {
				_, err := f.holds.Release(t.Context(), change(t, shop, h, 0))
				return err
			},
			then: func(f fixture, shop identity.Merchant, h hold.Hold) error {
				_, err := f.holds.Capture(t.Context(), change(t, shop, h, 1))
				return err
			},
			wantErr: hold.ErrInvalidState,
		},
		{
			name: "double capture",
			first: func(f fixture, shop identity.Merchant, h hold.Hold) error {
				_, err := f.holds.Capture(t.Context(), change(t, shop, h, 300_000))
				return err
			},
			then: func(f fixture, shop identity.Merchant, h hold.Hold) error {
				_, err := f.holds.Capture(t.Context(), change(t, shop, h, 1))
				return err
			},
			wantErr: hold.ErrInvalidState,
		},
		{
			name: "capture above what is held",
			first: func(f fixture, shop identity.Merchant, h hold.Hold) error {
				_, err := f.holds.Capture(t.Context(), change(t, shop, h, 200_000))
				return err
			},
			then: func(f fixture, shop identity.Merchant, h hold.Hold) error {
				_, err := f.holds.Capture(t.Context(), change(t, shop, h, 100_001))
				return err
			},
			wantErr: hold.ErrCaptureExceedsHold,
		},
		{
			name: "refund above what was captured",
			first: func(f fixture, shop identity.Merchant, h hold.Hold) error {
				_, err := f.holds.Capture(t.Context(), change(t, shop, h, 100_000))
				return err
			},
			then: func(f fixture, shop identity.Merchant, h hold.Hold) error {
				_, err := f.holds.Refund(t.Context(), change(t, shop, h, 100_001))
				return err
			},
			wantErr: hold.ErrRefundExceedsCapture,
		},
		{
			name: "release twice",
			first: func(f fixture, shop identity.Merchant, h hold.Hold) error {
				_, err := f.holds.Release(t.Context(), change(t, shop, h, 0))
				return err
			},
			then: func(f fixture, shop identity.Merchant, h hold.Hold) error {
				_, err := f.holds.Release(t.Context(), change(t, shop, h, 0))
				return err
			},
			wantErr: hold.ErrInvalidState,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			_, shop, h := f.authorized(t, 300_000)
			require.NoError(t, tt.first(f, shop, h))
			entries := f.entries(t)

			err := tt.then(f, shop, h)

			require.ErrorIs(t, err, tt.wantErr)
			require.Equal(t, entries, f.entries(t), "nothing was posted")
			f.books.RequireConsistent(t)
		})
	}
}

func TestRefund_ReturnsCapturedMoneyInParts(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wallet, shop, h := f.authorized(t, 300_000)
	_, err := f.holds.Capture(t.Context(), change(t, shop, h, 300_000))
	require.NoError(t, err)

	_, err = f.holds.Refund(t.Context(), change(t, shop, h, 100_000))
	require.NoError(t, err)
	last, err := f.holds.Refund(t.Context(), change(t, shop, h, 200_000))
	require.NoError(t, err)
	_, over := f.holds.Refund(t.Context(), change(t, shop, h, 1))

	require.Equal(t, int64(300_000), last.Hold.Refunded())
	require.Equal(t, hold.Captured, last.Hold.Status())
	require.ErrorIs(t, over, hold.ErrRefundExceedsCapture)
	require.Equal(t, int64(1_000_000), f.books.Balance(t, wallet.AccountID))
	require.Zero(t, f.merchantBalance(t, shop))
	f.books.RequireConsistent(t)
}

// QC 13: the job releases what an expired hold still has, once.
func TestReleaseExpired_ReturnsTheRestOnce(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wallet := f.customer(t, "0901000001", 1_000_000)
	shop := f.merchant(t, "0902000001", "spiffe://wallet/merchant/shop")
	short := authorize(t, shop, wallet, 300_000)
	short.Create.ExpiresIn = time.Minute
	result, err := f.authorize(t, short)
	require.NoError(t, err)
	_, err = f.holds.Capture(t.Context(), change(t, shop, result.Hold, 100_000))
	require.NoError(t, err)
	_, err = f.authorize(t, authorize(t, shop, wallet, 50_000))
	require.NoError(t, err)

	early, err := f.holds.ReleaseExpired(t.Context(), 100)
	require.NoError(t, err)
	f.clock.Advance(time.Minute)
	due, err := f.holds.ReleaseExpired(t.Context(), 100)
	require.NoError(t, err)
	again, err := f.holds.ReleaseExpired(t.Context(), 100)
	require.NoError(t, err)
	expired, err := f.holds.Get(t.Context(), shop, result.Hold.ID())
	require.NoError(t, err)

	require.Zero(t, early)
	require.Equal(t, 1, due, "only the hold past its expiry")
	require.Zero(t, again)
	require.Equal(t, hold.Expired, expired.Status())
	require.Equal(t, int64(200_000), expired.Released())
	require.Equal(t, int64(850_000), f.books.Balance(t, wallet.AccountID), "100,000 captured and 50,000 still held")
	f.books.RequireConsistent(t)
}

func TestGet_OnlyTheMerchantSeesItsPayment(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, shop, h := f.authorized(t, 100_000)
	other := f.merchant(t, "0902000002", "spiffe://wallet/merchant/other")

	got, err := f.holds.Get(t.Context(), shop, h.ID())
	require.NoError(t, err)
	_, theirs := f.holds.Get(t.Context(), other, h.ID())
	_, capture := f.holds.Capture(t.Context(), change(t, other, h, 1))

	require.Equal(t, h.Reference(), got.Reference())
	require.ErrorIs(t, theirs, hold.ErrHoldNotFound)
	require.ErrorIs(t, capture, hold.ErrHoldNotFound)
}

func TestCapture_ConcurrentCallsNeverTakeMoreThanHeld(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wallet, shop, h := f.authorized(t, 500_000)
	const callers = 12

	var wg sync.WaitGroup
	errs := make(chan error, callers)
	for i := range callers {
		wg.Go(func() {
			var err error
			if i%4 == 3 {
				_, err = f.holds.Release(t.Context(), change(t, shop, h, 0))
			} else {
				_, err = f.holds.Capture(t.Context(), change(t, shop, h, 100_000))
			}
			errs <- err
		})
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		if err != nil {
			require.ErrorIs(t, err, hold.ErrInvalidState)
		}
	}
	final, err := f.holds.Get(t.Context(), shop, h.ID())
	require.NoError(t, err)
	require.Equal(t, final.Amount().Minor(), final.Captured()+final.Released())
	require.Equal(t, final.Captured(), f.merchantBalance(t, shop))
	require.Equal(t, 1_000_000-final.Captured(), f.books.Balance(t, wallet.AccountID))
	f.requireHoldsEmpty(t)
	f.books.RequireConsistent(t)
}

func TestAuthorize_CountsAgainstTheDailyLimitUntilReleased(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wallet := f.customer(t, "0901000001", 100_000_000)
	shop := f.merchant(t, "0902000001", "spiffe://wallet/merchant/shop")
	var last hold.Hold
	for range 2 {
		result, err := f.authorize(t, authorize(t, shop, wallet, 20_000_000))
		require.NoError(t, err)
		last = result.Hold
	}
	_, err := f.authorize(t, authorize(t, shop, wallet, 10_000_000))
	require.NoError(t, err)

	_, overLimit := f.authorize(t, authorize(t, shop, wallet, 1))
	_, err = f.holds.Release(t.Context(), change(t, shop, last, 0))
	require.NoError(t, err)
	_, afterRelease := f.authorize(t, authorize(t, shop, wallet, 20_000_000))

	require.ErrorIs(t, overLimit, limits.ErrExceeded, "open holds count like transfers")
	require.NoError(t, afterRelease, "what a hold released stops counting")
}

func TestClose_RefusedWhileAPaymentIsHeld(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wallet, _, _ := f.authorized(t, 1_000_000)
	require.Zero(t, f.books.Balance(t, wallet.AccountID), "the wallet shows nothing left")
	actor := identity.Actor{UserID: wallet.UserID, SessionID: ids.New(), Role: identity.RoleCustomer}

	err := f.identity.Close(t.Context(), actor, identity.CloseCommand{Password: password})

	require.ErrorIs(t, err, identity.ErrBalanceNotZero, "a release or expiry would return money to a closed wallet")
}

func TestRefund_RefusedOnceThePayerClosed(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wallet, shop, h := f.authorized(t, 1_000_000)
	_, err := f.holds.Capture(t.Context(), change(t, shop, h, 1_000_000))
	require.NoError(t, err)
	actor := identity.Actor{UserID: wallet.UserID, SessionID: ids.New(), Role: identity.RoleCustomer}
	require.NoError(t, f.identity.Close(t.Context(), actor, identity.CloseCommand{Password: password}), "nothing is held any more")

	_, err = f.holds.Refund(t.Context(), change(t, shop, h, 400_000))

	require.ErrorIs(t, err, hold.ErrPayerClosed)
	require.ErrorIs(t, err, hold.ErrInvalidState)
	require.Equal(t, int64(1_000_000), f.merchantBalance(t, shop))
	require.Zero(t, f.books.Balance(t, wallet.AccountID))
	f.books.RequireConsistent(t)
}

func TestCapture_RefusedOnceTheHoldHasExpired(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wallet, shop, h := f.authorized(t, 300_000)
	f.clock.Advance(hold.DefaultTTL)

	_, err := f.holds.Capture(t.Context(), change(t, shop, h, 100_000))

	require.ErrorIs(t, err, hold.ErrInvalidState, "an expired authorization captures nothing, before the job releases it")
	require.Equal(t, int64(700_000), f.books.Balance(t, wallet.AccountID))
	require.Zero(t, f.merchantBalance(t, shop))
}
