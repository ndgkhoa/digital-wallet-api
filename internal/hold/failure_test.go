package hold_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/hold"
)

func TestAuthorize_ReportsEachFailedStepAndMovesNothing(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		table string
	}{
		{name: "hold entry", table: "postings"},
		{name: "hold row", table: "holds"},
		{name: "first operation", table: "hold_operations"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			wallet := f.customer(t, "0901000001", 1_000_000)
			shop := f.merchant(t, "0902000001", "spiffe://wallet/merchant/shop")
			cmd := authorize(t, shop, wallet, 300_000)
			f.failInserts(t, tt.table)

			_, failed := f.holds.Authorize(t.Context(), cmd)
			f.heal(t, tt.table)
			retried, err := f.holds.Authorize(t.Context(), cmd)

			require.ErrorContains(t, failed, "injected failure")
			require.NoError(t, err, "the failure released the key for a retry")
			require.False(t, retried.Replayed)
			require.Equal(t, int64(700_000), f.balance(t, wallet.AccountID), "only the retry moved money")
			f.requireLedgerConsistent(t)
		})
	}
}

func TestCapture_FailedWriteIsRetriedOnce(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, shop, h := f.authorized(t, 300_000)
	cmd := change(t, shop, h, 100_000)
	f.failOn(t, "UPDATE", "holds")

	_, failed := f.holds.Capture(t.Context(), cmd)
	f.heal(t, "holds")
	captured, err := f.holds.Capture(t.Context(), cmd)

	require.ErrorContains(t, failed, "injected failure")
	require.NoError(t, err)
	require.Equal(t, int64(100_000), captured.Hold.Captured())
	require.Equal(t, int64(100_000), f.balance(t, shop.Wallet.AccountID), "the failed attempt posted nothing")
	f.requireLedgerConsistent(t)
}

func TestHolds_ReportUnreadableTables(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, shop, h := f.authorized(t, 100_000)
	f.asOwner(t, "REVOKE SELECT ON holds FROM wallet_app")

	_, getErr := f.holds.Get(t.Context(), shop, h.ID())
	_, expireErr := f.holds.ReleaseExpired(t.Context(), 10)
	_, captureErr := f.holds.Capture(t.Context(), change(t, shop, h, 1))

	require.ErrorContains(t, getErr, "read hold")
	require.ErrorContains(t, expireErr, "find expired holds")
	require.ErrorContains(t, captureErr, "read hold")
}

func TestNewService_Rejects(t *testing.T) {
	t.Parallel()

	_, noDeps := hold.NewService(hold.Config{}, hold.Deps{})

	require.ErrorContains(t, noDeps, "hold service needs")
}
