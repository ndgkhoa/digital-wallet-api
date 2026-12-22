package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/funding"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

// withdrawalsFrom stands in for the payouts read, tested in funding.
type withdrawalsFrom struct {
	rows []funding.Unsettled
	err  error
}

func (w withdrawalsFrom) Unsettled(context.Context) ([]funding.Unsettled, error) {
	return w.rows, w.err
}

func TestFundingCollector_ReportsSuspenseAndUnsettledWithdrawals(t *testing.T) {
	t.Parallel()
	db := testkit.Postgres(t).Connect(t)
	ledgerService, err := ledger.NewService(ledger.Deps{DB: db})
	require.NoError(t, err)
	now := time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC)
	collector := newFundingCollector(withdrawalsFrom{rows: []funding.Unsettled{
		{Status: funding.Processing, Count: 2, Oldest: now.Add(-45 * time.Minute)},
	}}, ledgerService, testkit.NewClock(now))

	err = testutil.CollectAndCompare(collector, strings.NewReader(`
# HELP wallet_funding_suspense_balance_minor Money held in suspense for operators, in minor units.
# TYPE wallet_funding_suspense_balance_minor gauge
wallet_funding_suspense_balance_minor{currency="VND"} 0
# HELP wallet_funding_withdrawals_unsettled Withdrawals not yet settled or failed, by status.
# TYPE wallet_funding_withdrawals_unsettled gauge
wallet_funding_withdrawals_unsettled{status="pending"} 0
wallet_funding_withdrawals_unsettled{status="processing"} 2
# HELP wallet_funding_withdrawal_oldest_unsettled_seconds Age of the oldest withdrawal not yet settled or failed, by status.
# TYPE wallet_funding_withdrawal_oldest_unsettled_seconds gauge
wallet_funding_withdrawal_oldest_unsettled_seconds{status="pending"} 0
wallet_funding_withdrawal_oldest_unsettled_seconds{status="processing"} 2700
`))

	require.NoError(t, err)
}

func TestFundingCollector_ShowsAFailedReadAsAnError(t *testing.T) {
	t.Parallel()
	db := testkit.Postgres(t).Connect(t)
	ledgerService, err := ledger.NewService(ledger.Deps{DB: db})
	require.NoError(t, err)
	collector := newFundingCollector(withdrawalsFrom{err: errors.New("database is down")}, ledgerService, testkit.NewClock(time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC)))
	registry := prometheus.NewRegistry()
	require.NoError(t, registry.Register(collector))

	_, err = registry.Gather()

	require.ErrorContains(t, err, "database is down")
}
