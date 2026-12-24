package funding_test

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/funding"
	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/limits"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

func withdraw(tb testing.TB, c customer, amount int64, key string) funding.WithdrawCommand {
	tb.Helper()
	return funding.WithdrawCommand{UserID: c.id, IdempotencyKey: key, PIN: pin, Amount: testkit.VND(tb, amount), AccountNumber: accountNumber}
}

func TestWithdraw_HoldsTheMoneyAndSchedulesThePayout(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.customer(t, "0901000001", 1_000_000)

	result, err := f.withdrawals.Withdraw(t.Context(), withdraw(t, c, 400_000, ids.New().String()))

	require.NoError(t, err)
	w := result.Withdrawal
	require.Equal(t, funding.Pending, w.Status())
	require.Regexp(t, `^WDR-[A-Z2-7]{10}$`, w.Reference())
	require.Equal(t, "6789", w.AccountLast4())
	require.Equal(t, int64(600_000), f.books.Balance(t, c.wallet.AccountID))
	require.Equal(t, int64(400_000), f.total(t, ledger.WithdrawalsInFlight))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM river_job WHERE kind = 'withdrawal.requested' AND args->>'withdrawal_id' = $1", w.ID().String()))
	require.Zero(t, f.count(t, "SELECT count(*) FROM withdrawals WHERE position('0123456789' in encode(bank_account_ciphertext, 'escape')) > 0"),
		"the account number is never stored in clear")
	f.books.RequireConsistent(t)
}

func TestWithdraw_SameKeyReplaysTheFirstResult(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.customer(t, "0901000001", 1_000_000)
	key := ids.New().String()

	first, err := f.withdrawals.Withdraw(t.Context(), withdraw(t, c, 100_000, key))
	require.NoError(t, err)
	again, err := f.withdrawals.Withdraw(t.Context(), withdraw(t, c, 100_000, key))
	require.NoError(t, err)
	_, reused := f.withdrawals.Withdraw(t.Context(), withdraw(t, c, 200_000, key))

	require.True(t, again.Replayed)
	require.Equal(t, first.Withdrawal.ID(), again.Withdrawal.ID())
	require.ErrorIs(t, reused, idempotency.ErrReused)
	require.Equal(t, int64(900_000), f.books.Balance(t, c.wallet.AccountID))
}

func TestWithdraw_Rejects(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		amount  int64
		status  string
		wantErr error
	}{
		{name: "more than the balance", amount: 2_000_000, wantErr: ledger.ErrInsufficientFunds},
		{name: "above the per transaction limit", amount: 20_000_001, wantErr: limits.ErrExceeded},
		{name: "frozen wallet", amount: 100_000, status: "frozen", wantErr: funding.ErrWalletFrozen},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			c := f.customer(t, "0901000001", 1_000_000)
			f.database.AsOwner(t, "UPDATE wallets SET status = coalesce(nullif($1, ''), status) WHERE id = $2", tt.status, c.wallet.ID)
			cmd := withdraw(t, c, tt.amount, ids.New().String())

			_, err := f.withdrawals.Withdraw(t.Context(), cmd)
			_, replayed := f.withdrawals.Withdraw(t.Context(), cmd)

			require.ErrorIs(t, err, tt.wantErr)
			require.ErrorIs(t, replayed, tt.wantErr, "the rejection is stored with the key")
			require.Equal(t, int64(1_000_000), f.books.Balance(t, c.wallet.AccountID))
			require.Zero(t, f.count(t, "SELECT count(*) FROM withdrawals"))
		})
	}
}

func TestWithdraw_RefusesBadInput(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.customer(t, "0901000001", 1_000_000)
	tests := []struct {
		name    string
		change  func(*funding.WithdrawCommand)
		wantErr error
	}{
		{name: "short key", change: func(cmd *funding.WithdrawCommand) { cmd.IdempotencyKey = "short" }, wantErr: funding.ErrIdempotencyKey},
		{name: "account with letters", change: func(cmd *funding.WithdrawCommand) { cmd.AccountNumber = "01234ABC" }, wantErr: funding.ErrBankAccountInvalid},
		{name: "amount above the maximum", change: func(cmd *funding.WithdrawCommand) { cmd.Amount = testkit.VND(t, 1_000_000_000_001) }, wantErr: funding.ErrAmountOutOfRange},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := withdraw(t, c, 100_000, ids.New().String())
			tt.change(&cmd)

			_, err := f.withdrawals.Withdraw(t.Context(), cmd)

			require.ErrorIs(t, err, tt.wantErr)
		})
	}
}

func TestWithdraw_SharesTheDailyLimitWithTransfersAndFreesItOnFailure(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.customer(t, "0901000001", 100_000_000)
	var last funding.Withdrawal
	for range 2 {
		result, err := f.withdrawals.Withdraw(t.Context(), withdraw(t, c, 20_000_000, ids.New().String()))
		require.NoError(t, err)
		last = result.Withdrawal
	}
	f.transferOut(t, c, 10_000_000)

	_, overLimit := f.withdrawals.Withdraw(t.Context(), withdraw(t, c, 1, ids.New().String()))
	_, sent := f.payouts.Advance(t.Context(), last.ID())
	require.ErrorIs(t, sent, funding.ErrPayoutProcessing)
	f.settle(t, last, true)
	_, err := f.payouts.Advance(t.Context(), last.ID())
	require.NoError(t, err)
	_, afterRelease := f.withdrawals.Withdraw(t.Context(), withdraw(t, c, 20_000_000, ids.New().String()))

	require.ErrorIs(t, overLimit, limits.ErrExceeded, "two withdrawals and a transfer reach 50,000,000")
	require.NoError(t, afterRelease, "a failed withdrawal stops counting")
}

func TestWithdrawalsGet_OnlyTheOwnerSeesAWithdrawal(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	owner, other := f.customer(t, "0901000001", 1_000_000), f.customer(t, "0901000002", 0)
	result, err := f.withdrawals.Withdraw(t.Context(), withdraw(t, owner, 100_000, ids.New().String()))
	require.NoError(t, err)

	got, err := f.withdrawals.Get(t.Context(), owner.id, result.Withdrawal.ID())
	require.NoError(t, err)
	_, stranger := f.withdrawals.Get(t.Context(), other.id, result.Withdrawal.ID())
	_, missing := f.withdrawals.Get(t.Context(), owner.id, ids.New())

	require.Equal(t, result.Withdrawal.Reference(), got.Reference())
	require.ErrorIs(t, stranger, funding.ErrWithdrawalNotFound)
	require.ErrorIs(t, missing, funding.ErrWithdrawalNotFound)
}

func TestWithdraw_ConcurrentRequestsNeverOverdraw(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.customer(t, "0901000001", 1_000_000)
	const requests = 20

	var wg sync.WaitGroup
	errs := make(chan error, requests)
	for range requests {
		wg.Go(func() {
			_, err := f.withdrawals.Withdraw(t.Context(), withdraw(t, c, 100_000, ids.New().String()))
			errs <- err
		})
	}
	wg.Wait()
	close(errs)

	accepted := 0
	for err := range errs {
		if err == nil {
			accepted++
			continue
		}
		require.ErrorIs(t, err, ledger.ErrInsufficientFunds)
	}
	require.Equal(t, 10, accepted, "exactly what the balance covers")
	require.Zero(t, f.books.Balance(t, c.wallet.AccountID))
	f.books.RequireConsistent(t)
}

func TestClose_RefusedWhileAWithdrawalWaitsForTheBank(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.customer(t, "0901000001", 1_000_000)
	_, err := f.withdrawals.Withdraw(t.Context(), withdraw(t, c, 1_000_000, ids.New().String()))
	require.NoError(t, err)
	actor := identity.Actor{UserID: c.id, SessionID: ids.New(), Role: identity.RoleCustomer}
	require.Zero(t, f.books.Balance(t, c.wallet.AccountID), "the wallet shows nothing left")

	err = f.identity.Close(t.Context(), actor, identity.CloseCommand{Password: password})

	require.ErrorIs(t, err, identity.ErrBalanceNotZero, "a failed payout would return money to a closed wallet")
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM wallets WHERE id = $1 AND status = 'active'", c.wallet.ID))
}
