package jobs

import (
	"context"
	"errors"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"

	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/reconcile"
)

const (
	// reconcileEvery picks up the bank's file within an hour of it appearing; a run that finds nothing new writes nothing.
	reconcileEvery = time.Hour
	// reconcileTimeout stays below rescueStuckJobsAfter, so a slow run is never started a second time.
	reconcileTimeout = 100 * time.Second
)

// ReconciliationDueArgs is inserted by River's periodic scheduler; it has no arguments.
type ReconciliationDueArgs struct{}

// Reconciler reconciles the last finished day and reruns the one before.
type Reconciler interface {
	Daily(ctx context.Context) ([]reconcile.Summary, error)
}

// LedgerVerifier recomputes every balance and lists what disagrees.
type LedgerVerifier interface {
	Verify(ctx context.Context) (ledger.VerifyReport, error)
}

// Reconciliation is what the daily job needs; the gauge is set to what the ledger check lists.
type Reconciliation struct {
	Reconciler      Reconciler
	Ledger          LedgerVerifier
	Inconsistencies prometheus.Gauge
}

type ReconciliationDueWorker struct {
	river.WorkerDefaults[ReconciliationDueArgs]
	deps Reconciliation
}

func (ReconciliationDueArgs) Kind() string { return "reconciliation.due" }

func (w *ReconciliationDueWorker) Timeout(*river.Job[ReconciliationDueArgs]) time.Duration {
	return reconcileTimeout
}

// Work checks the ledger first, so the gauge stays current while the bank has no file yet.
func (w *ReconciliationDueWorker) Work(ctx context.Context, _ *river.Job[ReconciliationDueArgs]) error {
	report, err := w.deps.Ledger.Verify(ctx)
	if err != nil {
		return err
	}
	w.deps.Inconsistencies.Set(float64(len(report.MismatchedAccounts) + len(report.UnbalancedEntries)))
	if _, err := w.deps.Reconciler.Daily(ctx); err != nil && !errors.Is(err, reconcile.ErrFileNotFound) {
		return err
	}
	return nil
}

func reconciliationJob() *river.PeriodicJob {
	return river.NewPeriodicJob(river.PeriodicInterval(reconcileEvery),
		func() (river.JobArgs, *river.InsertOpts) { return ReconciliationDueArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}
