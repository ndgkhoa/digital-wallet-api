package hold_test

import (
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/hold"
	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/sample"
)

func TestCreate_MovesNothingUntilTheCustomerApproves(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wallet := f.customer(t, "0901000001", 1_000_000)
	shop := f.merchant(t, "0902000001", "spiffe://wallet/merchant/shop")

	created, err := f.holds.Create(t.Context(), authorize(t, shop, wallet, 300_000).Create)
	require.NoError(t, err)
	seen, err := f.approvals.Get(t.Context(), wallet.UserID, created.Hold.ID())
	require.NoError(t, err)

	require.Equal(t, hold.Pending, created.Hold.Status())
	require.Equal(t, start.Add(hold.ApprovalWindow), created.Hold.ExpiresAt())
	require.Equal(t, sample.Get().TestData.MerchantName, seen.MerchantName(), "the customer sees who asks")
	require.Zero(t, f.entries(t))
	require.Equal(t, int64(1_000_000), f.books.Balance(t, wallet.AccountID))
}

func TestApprove_Refuses(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		approve func(f fixture, payer, other identity.Wallet, h hold.Hold) error
		wantErr error
	}{
		{
			name: "after the approval window",
			approve: func(f fixture, payer, _ identity.Wallet, h hold.Hold) error {
				f.clock.Advance(hold.ApprovalWindow)
				_, err := f.approvals.Approve(t.Context(), approval(payer, h, ids.New().String()))
				return err
			},
			wantErr: hold.ErrInvalidState,
		},
		{
			name: "a second time with a new key",
			approve: func(f fixture, payer, _ identity.Wallet, h hold.Hold) error {
				_, err := f.approvals.Approve(t.Context(), approval(payer, h, ids.New().String()))
				require.NoError(t, err)
				_, err = f.approvals.Approve(t.Context(), approval(payer, h, ids.New().String()))
				return err
			},
			wantErr: hold.ErrInvalidState,
		},
		{
			name: "someone else's approved payment",
			approve: func(f fixture, payer, other identity.Wallet, h hold.Hold) error {
				_, err := f.approvals.Approve(t.Context(), approval(payer, h, ids.New().String()))
				require.NoError(t, err)
				_, err = f.approvals.Approve(t.Context(), approval(other, h, ids.New().String()))
				return err
			},
			wantErr: hold.ErrHoldNotFound,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			payer := f.customer(t, "0901000001", 1_000_000)
			other := f.customer(t, "0901000002", 1_000_000)
			shop := f.merchant(t, "0902000001", "spiffe://wallet/merchant/shop")
			created, err := f.holds.Create(t.Context(), authorize(t, shop, payer, 300_000).Create)
			require.NoError(t, err)

			err = tt.approve(f, payer, other, created.Hold)

			require.ErrorIs(t, err, tt.wantErr)
			require.Equal(t, int64(1_000_000), f.books.Balance(t, other.AccountID))
			f.books.RequireConsistent(t)
		})
	}
}

func TestPending_RefusesWhatNeedsAnApproval(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	payer := f.customer(t, "0901000001", 1_000_000)
	shop := f.merchant(t, "0902000001", "spiffe://wallet/merchant/shop")
	created, err := f.holds.Create(t.Context(), authorize(t, shop, payer, 300_000).Create)
	require.NoError(t, err)
	badKey := approval(payer, created.Hold, "short")

	_, refund := f.holds.Refund(t.Context(), change(t, shop, created.Hold, 1))
	_, release := f.holds.Release(t.Context(), change(t, shop, created.Hold, 0))
	_, key := f.approvals.Approve(t.Context(), badKey)

	require.ErrorIs(t, refund, hold.ErrInvalidState)
	require.ErrorIs(t, release, hold.ErrInvalidState)
	require.ErrorIs(t, key, idempotency.ErrInvalidKey)
	require.Zero(t, f.entries(t))
}

func TestApprove_NeedsThePayersPIN(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	payer := f.customer(t, "0901000001", 1_000_000)
	shop := f.merchant(t, "0902000001", "spiffe://wallet/merchant/shop")
	created, err := f.holds.Create(t.Context(), authorize(t, shop, payer, 300_000).Create)
	require.NoError(t, err)
	cmd := approval(payer, created.Hold, ids.New().String())
	cmd.PIN = "975310"

	_, err = f.approvals.Approve(t.Context(), cmd)

	var incorrect *identity.PINIncorrectError
	require.ErrorAs(t, err, &incorrect)
	require.Zero(t, f.entries(t))
}

func TestApprove_OnlyThePayerSeesItAfterwards(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	payer, _, h := f.authorized(t, 100_000)
	other := f.customer(t, "0901000002", 0)

	mine, err := f.approvals.Get(t.Context(), payer.UserID, h.ID())
	require.NoError(t, err)
	_, theirs := f.approvals.Get(t.Context(), other.UserID, h.ID())

	require.Equal(t, payer.ID, mine.WalletID())
	require.ErrorIs(t, theirs, hold.ErrHoldNotFound)
}

func TestApprove_TwoCustomersAtOnceOnlyOnePays(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	shop := f.merchant(t, "0902000001", "spiffe://wallet/merchant/shop")
	payers := []identity.Wallet{f.customer(t, "0901000001", 1_000_000), f.customer(t, "0901000002", 1_000_000)}
	created, err := f.holds.Create(t.Context(), authorize(t, shop, payers[0], 300_000).Create)
	require.NoError(t, err)

	var wg sync.WaitGroup
	errs := make([]error, len(payers))
	for i, w := range payers {
		wg.Go(func() {
			_, errs[i] = f.approvals.Approve(t.Context(), approval(w, created.Hold, ids.New().String()))
		})
	}
	wg.Wait()

	failed := 0
	for _, err := range errs {
		if err != nil {
			require.ErrorIs(t, err, hold.ErrHoldNotFound, "the other payer is not told it was paid")
			failed++
		}
	}
	require.Equal(t, 1, failed)
	require.Equal(t, int64(1_700_000), f.books.Balance(t, payers[0].AccountID)+f.books.Balance(t, payers[1].AccountID))
	f.books.RequireConsistent(t)
}

func TestReleaseExpired_EndsAnUnapprovedPaymentWithoutPosting(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wallet := f.customer(t, "0901000001", 1_000_000)
	shop := f.merchant(t, "0902000001", "spiffe://wallet/merchant/shop")
	created, err := f.holds.Create(t.Context(), authorize(t, shop, wallet, 300_000).Create)
	require.NoError(t, err)

	f.clock.Advance(hold.ApprovalWindow + time.Second)
	ended, err := f.holds.ReleaseExpired(t.Context(), 10)
	require.NoError(t, err)
	got, err := f.holds.Get(t.Context(), shop, created.Hold.ID())
	require.NoError(t, err)
	_, approve := f.approvals.Approve(t.Context(), approval(wallet, created.Hold, ids.New().String()))

	require.Equal(t, 1, ended)
	require.Equal(t, hold.Expired, got.Status())
	require.Zero(t, f.entries(t))
	require.ErrorIs(t, approve, hold.ErrInvalidState)
}

func TestNewApprovals_Rejects(t *testing.T) {
	t.Parallel()

	_, err := hold.NewApprovals(nil, nil)

	require.ErrorContains(t, err, "approvals need")
}

// checkViolation is SQLSTATE 23514, raised by the holds checks and transition trigger.
const checkViolation = "23514"

func TestHolds_DatabaseRefusesSkippingApprovalOrChangingThePayer(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	payer, shop, approved := f.authorized(t, 100_000)
	other := f.customer(t, "0901000002", 0)
	pending, err := f.holds.Create(t.Context(), authorize(t, shop, payer, 100_000).Create)
	require.NoError(t, err)
	tests := []struct {
		name string
		sql  string
		args []any
	}{
		{name: "pending to captured", sql: "UPDATE holds SET status = 'captured', captured = amount WHERE id = $1", args: []any{pending.Hold.ID()}},
		{name: "a second payer", sql: "UPDATE holds SET wallet_id = $2, account_id = $3 WHERE id = $1", args: []any{approved.ID(), other.ID, other.AccountID}},
		{name: "authorized without a payer", sql: "UPDATE holds SET status = 'authorized', expires_at = expires_at WHERE id = $1", args: []any{pending.Hold.ID()}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := f.db.Pool().Exec(t.Context(), tt.sql, tt.args...)

			var pgErr *pgconn.PgError
			require.ErrorAs(t, err, &pgErr)
			require.Equal(t, checkViolation, pgErr.Code, "the app's own role is refused too")
		})
	}
}
