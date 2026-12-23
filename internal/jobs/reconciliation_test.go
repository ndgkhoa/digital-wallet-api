package jobs_test

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/riverqueue/river"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/jobs"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/reconcile"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

// reconciler stands in for the reconciliation service and counts its runs.
type reconciler struct {
	err   error
	calls *atomic.Int64
}

func (r reconciler) Daily(context.Context) ([]reconcile.Summary, error) {
	r.calls.Add(1)
	return nil, r.err
}

// verifier reports a fixed ledger check.
type verifier struct {
	report ledger.VerifyReport
}

func (v verifier) Verify(context.Context) (ledger.VerifyReport, error) {
	return v.report, nil
}

func TestReconciliationDueWorker(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		err       error
		wantEvent river.EventKind
	}{
		{name: "a day reconciled", wantEvent: river.EventKindJobCompleted},
		{name: "the bank has no file yet", err: reconcile.ErrFileNotFound, wantEvent: river.EventKindJobCompleted},
		{name: "the bank is down", err: errors.New("bank did not answer"), wantEvent: river.EventKindJobFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			db := testkit.Postgres(t).Connect(t)
			calls := &atomic.Int64{}
			gauge := prometheus.NewGauge(prometheus.GaugeOpts{Name: "wallet_ledger_inconsistencies"})
			client, err := jobs.NewClient(db.Pool(), slog.New(slog.DiscardHandler), jobs.Config{Concurrency: 1, SoftStopTimeout: time.Second},
				jobs.Workers{Reconciliation: jobs.Reconciliation{
					Reconciler:      reconciler{err: tt.err, calls: calls},
					Ledger:          verifier{report: ledger.VerifyReport{MismatchedAccounts: []uuid.UUID{ids.New()}, UnbalancedEntries: []uuid.UUID{ids.New(), ids.New()}}},
					Inconsistencies: gauge,
				}})
			require.NoError(t, err)
			events, cancel := client.Subscribe(tt.wantEvent)
			defer cancel()

			require.NoError(t, client.Start(t.Context()))
			t.Cleanup(func() { _ = client.Stop(context.WithoutCancel(t.Context())) })

			select {
			case got := <-events:
				require.Equal(t, "reconciliation.due", got.Job.Kind)
			case <-time.After(30 * time.Second):
				t.Fatal("the periodic job did not run on start")
			}
			require.Equal(t, int64(1), calls.Load())
			require.InDelta(t, 3, testutil.ToFloat64(gauge), 0, "one account and two entries disagree")
		})
	}
}

func TestNewClient_ReconciliationNeedsTheLedgerAndAGauge(t *testing.T) {
	t.Parallel()
	db := testkit.Postgres(t).Connect(t)

	_, err := jobs.NewClient(db.Pool(), slog.New(slog.DiscardHandler), jobs.Config{},
		jobs.Workers{Reconciliation: jobs.Reconciliation{Reconciler: reconciler{calls: &atomic.Int64{}}}})

	require.ErrorContains(t, err, "ledger and a gauge")
}
