package ledger_test

import (
	"context"
	"math/rand/v2"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
)

func (f fixture) postSwept(ctx context.Context, entry ledger.Entry, sweep ledger.Sweep) (ledger.Entry, error) {
	var posted ledger.Entry
	err := f.db.InTx(ctx, func(tx pgx.Tx) error {
		var err error
		posted, err = f.ledger.PostSwept(ctx, tx, entry, sweep)
		return err
	})
	return posted, err
}

func spend(tb testingT, from, to uuid.UUID, amount int64) ledger.Entry {
	tb.Helper()
	entry, err := ledger.NewEntry(ids.New(), "refund", ids.New().String(), ledger.Debit(from, vnd(tb, amount)), ledger.Credit(to, vnd(tb, amount)))
	require.NoError(tb, err)
	return entry
}

func TestPostSwept_SpendsWhatTheReceiptAccountsHold(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	main, customer := f.wallet(t, 100), f.wallet(t, 0)
	receipts := []uuid.UUID{f.wallet(t, 200), f.wallet(t, 0), f.wallet(t, 300)}

	_, err := f.postSwept(t.Context(), spend(t, main, customer, 550), ledger.Sweep{Into: main, From: receipts})

	require.NoError(t, err)
	require.Equal(t, int64(50), f.balance(t, main))
	require.Equal(t, int64(550), f.balance(t, customer))
	for _, id := range receipts {
		require.Zero(t, f.balance(t, id))
	}
	f.requireConsistent(t)
}

func TestPostSwept_WithNothingToSweepOnlyPostsTheEntry(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	main, customer, empty := f.wallet(t, 100), f.wallet(t, 0), f.wallet(t, 0)

	_, withoutReceipts := f.postSwept(t.Context(), spend(t, main, customer, 40), ledger.Sweep{Into: main})
	_, withEmptyReceipts := f.postSwept(t.Context(), spend(t, main, customer, 60), ledger.Sweep{Into: main, From: []uuid.UUID{empty}})

	require.NoError(t, withoutReceipts)
	require.NoError(t, withEmptyReceipts)
	require.Zero(t, f.balance(t, main))
	require.Equal(t, int64(100), f.balance(t, customer))
	f.requireConsistent(t)
}

func TestPostSwept_TooLittleEvenAfterTheSweepChangesNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	main, customer, receipt := f.wallet(t, 0), f.wallet(t, 0), f.wallet(t, 100)

	_, err := f.postSwept(t.Context(), spend(t, main, customer, 200), ledger.Sweep{Into: main, From: []uuid.UUID{receipt}})

	require.ErrorIs(t, err, ledger.ErrInsufficientFunds)
	require.Zero(t, f.balance(t, main))
	require.Equal(t, int64(100), f.balance(t, receipt))
	f.requireConsistent(t)
}

func TestPostSwept_ConcurrentWithPaymentsKeepsTheBooks(t *testing.T) {
	t.Parallel()
	const (
		payers   = 8
		opening  = 1_000
		payments = 300
		refunds  = 100
	)
	f := newFixture(t)
	fees := f.system(t, ledger.FeeRevenueAccounts()[0])
	main, refunded := f.wallet(t, 0), f.wallet(t, 0)
	receipts := make([]uuid.UUID, ledger.Shards)
	for i := range receipts {
		receipts[i] = f.wallet(t, 0)
	}
	accounts := make([]uuid.UUID, payers)
	for i := range accounts {
		accounts[i] = f.wallet(t, opening)
	}

	errs := make(chan error, payments+refunds)
	var wg sync.WaitGroup
	for range payments {
		wg.Go(func() {
			errs <- transfer(t.Context(), f, accounts[rand.N(payers)], receipts[rand.N(len(receipts))], fees, rand.Int64N(20)+1)
		})
	}
	for range refunds {
		wg.Go(func() {
			errs <- refund(t.Context(), f, ledger.Sweep{Into: main, From: receipts}, refunded, rand.Int64N(30)+1)
		})
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		if err != nil {
			require.ErrorIs(t, err, ledger.ErrInsufficientFunds)
		}
	}
	held := f.balance(t, main) + f.balance(t, refunded) + f.balance(t, fees)
	for _, id := range receipts {
		held += f.balance(t, id)
	}
	for _, id := range accounts {
		held += f.balance(t, id)
	}
	require.Equal(t, int64(payers*opening), held)
	require.Positive(t, f.balance(t, refunded), "some refunds spent swept money")
	f.requireConsistent(t)
}

func refund(ctx context.Context, f fixture, sweep ledger.Sweep, to uuid.UUID, amount int64) error {
	value, err := money.New(amount, money.VND)
	if err != nil {
		return err
	}
	entry, err := ledger.NewEntry(ids.New(), "refund", ids.New().String(), ledger.Debit(sweep.Into, value), ledger.Credit(to, value))
	if err != nil {
		return err
	}
	_, err = f.postSwept(ctx, entry, sweep)
	return err
}

func TestPostSwept_UnknownReceiptAccountChangesNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	main, customer := f.wallet(t, 100), f.wallet(t, 0)

	_, err := f.postSwept(t.Context(), spend(t, main, customer, 50), ledger.Sweep{Into: main, From: []uuid.UUID{ids.New()}})

	require.ErrorIs(t, err, ledger.ErrAccountNotFound)
	require.Equal(t, int64(100), f.balance(t, main))
}
