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

	"github.com/ndgkhoa/digital-wallet-api/internal/reconcile"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

// breaksFrom stands in for the reconciliation read, tested in reconcile.
type breaksFrom struct {
	rows    []reconcile.Unresolved
	days    reconcile.Timeliness
	err     error
	daysErr error
}

func (b breaksFrom) Unresolved(context.Context) ([]reconcile.Unresolved, error) {
	return b.rows, b.err
}

func (b breaksFrom) Timeliness(context.Context) (reconcile.Timeliness, error) {
	return b.days, errors.Join(b.err, b.daysErr)
}

func TestReconcileCollector_ReportsEveryTypeOfBreak(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC)
	collector := newReconcileCollector(breaksFrom{rows: []reconcile.Unresolved{
		{Type: reconcile.AmountDiffers, Count: 2, Oldest: now.Add(-25 * time.Hour)},
	}, days: reconcile.Timeliness{Days: 30, OnTime: 29}}, testkit.NewClock(now))

	err := testutil.CollectAndCompare(collector, strings.NewReader(`
# HELP wallet_reconcile_break_oldest_unresolved_seconds Age of the oldest settlement break not yet resolved, by type.
# TYPE wallet_reconcile_break_oldest_unresolved_seconds gauge
wallet_reconcile_break_oldest_unresolved_seconds{type="amount_differs"} 90000
wallet_reconcile_break_oldest_unresolved_seconds{type="duplicate"} 0
wallet_reconcile_break_oldest_unresolved_seconds{type="missing_at_bank"} 0
wallet_reconcile_break_oldest_unresolved_seconds{type="missing_in_ledger"} 0
wallet_reconcile_break_oldest_unresolved_seconds{type="reference_differs"} 0
wallet_reconcile_break_oldest_unresolved_seconds{type="timing"} 0
# HELP wallet_reconcile_breaks_unresolved Settlement breaks not yet resolved, by type.
# TYPE wallet_reconcile_breaks_unresolved gauge
wallet_reconcile_breaks_unresolved{type="amount_differs"} 2
wallet_reconcile_breaks_unresolved{type="duplicate"} 0
wallet_reconcile_breaks_unresolved{type="missing_at_bank"} 0
wallet_reconcile_breaks_unresolved{type="missing_in_ledger"} 0
wallet_reconcile_breaks_unresolved{type="reference_differs"} 0
wallet_reconcile_breaks_unresolved{type="timing"} 0
# HELP wallet_reconcile_days_total Business dates due or reconciled, by whether they were reconciled by the deadline.
# TYPE wallet_reconcile_days_total counter
wallet_reconcile_days_total{on_time="false"} 1
wallet_reconcile_days_total{on_time="true"} 29
`))

	require.NoError(t, err)
}

func TestReconcileCollector_ShowsAFailedReadAsAnError(t *testing.T) {
	t.Parallel()
	collector := newReconcileCollector(breaksFrom{err: errors.New("database is down")}, testkit.NewClock(time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC)))
	registry := prometheus.NewRegistry()
	require.NoError(t, registry.Register(collector))

	_, err := registry.Gather()

	require.ErrorContains(t, err, "database is down")
}

func TestReconcileCollector_KeepsTheBreakGaugesWhenTimelinessFails(t *testing.T) {
	t.Parallel()
	collector := newReconcileCollector(breaksFrom{daysErr: errors.New("statement timeout")}, testkit.NewClock(time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC)))
	registry := prometheus.NewRegistry()
	require.NoError(t, registry.Register(collector))

	families, err := registry.Gather()

	require.ErrorContains(t, err, "statement timeout")
	var names []string
	for _, family := range families {
		names = append(names, family.GetName())
	}
	require.Contains(t, names, "wallet_reconcile_break_oldest_unresolved_seconds", "the alert on old breaks must not go blind")
}
