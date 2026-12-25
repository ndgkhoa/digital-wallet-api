package transfer_test

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
)

func TestSend_ConcurrentSpendsNeverOverdraw(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	// 10,000 + the 1,000 minimum fee each: the balance pays for exactly 25 of 200.
	alice, bob := f.user(t, "0912345678", 25*11_000), f.user(t, "0987654321", 0)
	var succeeded, refused atomic.Int64
	var wg sync.WaitGroup
	for range 200 {
		wg.Go(func() {
			_, err := f.transfers.Send(t.Context(), send(t, alice, bob, 10_000, newKey()))
			switch {
			case err == nil:
				succeeded.Add(1)
			case errors.Is(err, ledger.ErrInsufficientFunds):
				refused.Add(1)
			default:
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
	wg.Wait()

	require.Equal(t, int64(25), succeeded.Load())
	require.Equal(t, int64(175), refused.Load())
	require.Zero(t, f.books.Balance(t, alice.wallet.AccountID))
	require.Equal(t, int64(250_000), f.books.Balance(t, bob.wallet.AccountID))
	require.Equal(t, 25, f.events(t))
	f.books.RequireConsistent(t)
}

func TestSend_TwoWayTransfersDoNotDeadlock(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice, bob := f.user(t, "0912345678", 10_000_000), f.user(t, "0987654321", 10_000_000)
	var wg sync.WaitGroup
	for i := range 100 {
		from, to := alice, bob
		if i%2 == 1 {
			from, to = bob, alice
		}
		wg.Go(func() {
			_, err := f.transfers.Send(t.Context(), send(t, from, to, 10_000, newKey()))
			if err != nil {
				t.Errorf("transfer failed: %v", err)
			}
		})
	}
	wg.Wait()

	require.Equal(t, int64(20_000_000-100*1_000), f.books.Balance(t, alice.wallet.AccountID)+f.books.Balance(t, bob.wallet.AccountID))
	f.books.RequireConsistent(t)
}

func TestSend_RetryStormWithOneKeyMovesMoneyOnce(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice, bob := f.user(t, "0912345678", 1_000_000), f.user(t, "0987654321", 0)
	key := newKey()
	var made, replayed, inProgress atomic.Int64
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			result, err := f.transfers.Send(t.Context(), send(t, alice, bob, 10_000, key))
			switch {
			case errors.Is(err, idempotency.ErrInProgress):
				inProgress.Add(1)
			case err != nil:
				t.Errorf("unexpected error: %v", err)
			case result.Replayed:
				replayed.Add(1)
			default:
				made.Add(1)
			}
		})
	}
	wg.Wait()

	require.Equal(t, int64(1), made.Load())
	require.Equal(t, int64(49), replayed.Load()+inProgress.Load())
	require.Equal(t, int64(10_000), f.books.Balance(t, bob.wallet.AccountID))
}
