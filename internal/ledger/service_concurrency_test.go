package ledger_test

import (
	"context"
	"math/rand/v2"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
)

func TestService_Post_ConcurrentTransfersKeepTheBooks(t *testing.T) {
	t.Parallel()
	const (
		wallets   = 10
		opening   = 1_000
		transfers = 500
	)
	f := newFixture(t)
	fees := f.system(t, ledger.FeeRevenueAccounts()[0])
	accounts := make([]uuid.UUID, wallets)
	for i := range accounts {
		accounts[i] = f.wallet(t, opening)
	}

	errs := make(chan error, transfers)
	var wg sync.WaitGroup
	for range transfers {
		wg.Go(func() {
			from, to := rand.N(wallets), rand.N(wallets-1)
			if to >= from {
				to++
			}
			errs <- transfer(t.Context(), f, accounts[from], accounts[to], fees, rand.Int64N(50)+1)
		})
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		if err != nil {
			require.ErrorIs(t, err, ledger.ErrInsufficientFunds)
		}
	}
	var total int64
	for _, account := range accounts {
		balance := f.balance(t, account)
		require.GreaterOrEqual(t, balance, int64(0))
		total += balance
	}
	require.Equal(t, int64(wallets*opening), total+f.balance(t, fees))
	f.requireConsistent(t)
}

func transfer(ctx context.Context, f fixture, from, to, fees uuid.UUID, amount int64) error {
	sent, err := money.New(amount+1, money.VND)
	if err != nil {
		return err
	}
	received, err := money.New(amount, money.VND)
	if err != nil {
		return err
	}
	fee, err := money.New(1, money.VND)
	if err != nil {
		return err
	}
	entry, err := ledger.NewEntry(ids.New(), "transfer", ids.New().String(),
		ledger.Debit(from, sent), ledger.Credit(to, received), ledger.Credit(fees, fee))
	if err != nil {
		return err
	}
	_, err = f.post(ctx, entry)
	return err
}
