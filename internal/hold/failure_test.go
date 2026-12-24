package hold_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/hold"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
)

func TestAuthorize_ReportsEachFailedStepAndMovesNothing(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		kind  string
		table string
	}{
		{name: "hold entry", kind: "INSERT", table: "postings"},
		{name: "payment row", kind: "INSERT", table: "holds"},
		{name: "first operation", kind: "INSERT", table: "hold_operations"},
		{name: "approval of the payment", kind: "UPDATE", table: "holds"},
		{name: "the merchant's webhook", kind: "INSERT", table: "webhook_deliveries"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			wallet := f.customer(t, "0901000001", 1_000_000)
			shop := f.merchant(t, "0902000001", "spiffe://wallet/merchant/shop")
			_, _, err := f.webhooks.CreateEndpoint(t.Context(), shop.UserID, "https://shop.example/hooks")
			require.NoError(t, err)
			cmd := authorize(t, shop, wallet, 300_000)
			f.database.FailOn(t, tt.kind, tt.table)

			_, failed := f.authorize(t, cmd)
			f.database.Heal(t, tt.table)
			retried, err := f.authorize(t, cmd)

			require.ErrorContains(t, failed, "injected failure")
			require.NoError(t, err, "the failure released the key for a retry")
			require.False(t, retried.Replayed)
			require.Equal(t, int64(700_000), f.books.Balance(t, wallet.AccountID), "only the retry moved money")
			f.books.RequireConsistent(t)
		})
	}
}

func TestCapture_FailedWriteIsRetriedOnce(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, shop, h := f.authorized(t, 300_000)
	cmd := change(t, shop, h, 100_000)
	f.database.FailOn(t, "UPDATE", "holds")

	_, failed := f.holds.Capture(t.Context(), cmd)
	f.database.Heal(t, "holds")
	captured, err := f.holds.Capture(t.Context(), cmd)

	require.ErrorContains(t, failed, "injected failure")
	require.NoError(t, err)
	require.Equal(t, int64(100_000), captured.Hold.Captured())
	require.Equal(t, int64(100_000), f.merchantBalance(t, shop), "the failed attempt posted nothing")
	f.books.RequireConsistent(t)
}

func TestHolds_ReportUnreadableTables(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, shop, h := f.authorized(t, 100_000)
	f.database.AsOwner(t, "REVOKE SELECT ON holds FROM wallet_app")

	payer, err := f.wallets.Find(t.Context(), h.WalletID())
	require.NoError(t, err)

	_, getErr := f.holds.Get(t.Context(), shop, h.ID())
	_, customerErr := f.approvals.Get(t.Context(), payer.UserID, h.ID())
	_, approveErr := f.approvals.Approve(t.Context(), approval(payer, h, ids.New().String()))
	_, expireErr := f.holds.ReleaseExpired(t.Context(), 10)
	_, captureErr := f.holds.Capture(t.Context(), change(t, shop, h, 1))

	require.ErrorContains(t, getErr, "read hold")
	require.ErrorContains(t, customerErr, "read hold")
	require.ErrorContains(t, approveErr, "read hold")
	require.ErrorContains(t, expireErr, "find expired holds")
	require.ErrorContains(t, captureErr, "read hold")
}

func TestNewService_Rejects(t *testing.T) {
	t.Parallel()

	_, noDeps := hold.NewService(hold.Config{}, hold.Deps{})

	require.ErrorContains(t, noDeps, "hold service needs")
}
