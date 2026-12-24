// Package jobs runs River jobs, inserted in the transaction that causes them.
package jobs

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"
	"github.com/riverqueue/rivercontrib/otelriver"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry/logkey"
)

const rescueStuckJobsAfter = 2 * time.Minute

type Config struct {
	// Concurrency of zero makes an insert-only client.
	Concurrency     int
	SoftStopTimeout time.Duration
}

// Workers hold worker dependencies; a nil one leaves its kind unregistered.
type Workers struct {
	Deposits DepositConfirmer
	Payouts  PayoutAdvancer
	Holds    HoldExpirer
	Webhooks WebhookDeliverer
	// Reconciliation is registered only when its reconciler is set.
	Reconciliation Reconciliation
	// Delays are left zero by a client that only inserts.
	Delays Delays
}

// jobLog writes each job's one summary log line.
type jobLog struct {
	river.MiddlewareDefaults
	logger *slog.Logger
}

// NewClient registers all workers, so inserting an unknown kind fails fast.
func NewClient(pool *pgxpool.Pool, logger *slog.Logger, cfg Config, deps Workers) (*river.Client[pgx.Tx], error) {
	if pool == nil || logger == nil || cfg.Concurrency < 0 {
		return nil, errors.New("jobs need a pool, a logger and a concurrency of zero or more")
	}
	workers := river.NewWorkers()
	if err := addEventWorkers(workers, deps); err != nil {
		return nil, err
	}
	periodic, err := addPeriodicWorkers(workers, deps)
	if err != nil {
		return nil, err
	}
	config := &river.Config{
		Logger:  logger,
		Workers: workers,
		// otelriver comes first, so the job's log line carries its trace ID.
		Middleware: []rivertype.Middleware{
			otelriver.NewMiddleware(&otelriver.MiddlewareConfig{EnableTracePropagation: true, EnableWorkSpanJobKindSuffix: true}),
			&jobLog{logger: logger},
		},
		SoftStopTimeout: cfg.SoftStopTimeout,
		// A killed worker's job runs again after this, past the longest timeout.
		RescueStuckJobsAfter: rescueStuckJobsAfter,
		PeriodicJobs:         periodic,
	}
	if cfg.Concurrency > 0 {
		config.Queues = map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: cfg.Concurrency}}
	}
	return river.NewClient(riverpgxv5.New(pool), config)
}

// addEventWorkers registers the workers of jobs a change inserts.
func addEventWorkers(workers *river.Workers, deps Workers) error {
	if err := river.AddWorkerSafely(workers, &TransferCompletedWorker{}); err != nil {
		return err
	}
	if deps.Deposits != nil {
		if err := river.AddWorkerSafely(workers, &DepositReportedWorker{deposits: deps.Deposits}); err != nil {
			return err
		}
	}
	if deps.Webhooks != nil {
		if err := river.AddWorkerSafely(workers, &WebhookRequestedWorker{webhooks: deps.Webhooks, delay: deps.Delays.Webhook}); err != nil {
			return err
		}
	}
	if deps.Payouts != nil {
		if err := river.AddWorkerSafely(workers, &WithdrawalRequestedWorker{payouts: deps.Payouts}); err != nil {
			return err
		}
		return river.AddWorkerSafely(workers, &WithdrawalReportedWorker{payouts: deps.Payouts, delay: deps.Delays.Withdrawal})
	}
	return nil
}

// addPeriodicWorkers registers the scheduled workers and their schedules.
func addPeriodicWorkers(workers *river.Workers, deps Workers) ([]*river.PeriodicJob, error) {
	var periodic []*river.PeriodicJob
	if deps.Holds != nil {
		if err := river.AddWorkerSafely(workers, &HoldsExpiredWorker{holds: deps.Holds}); err != nil {
			return nil, err
		}
		periodic = append(periodic, holdExpiryJob())
	}
	if r := deps.Reconciliation; r.Reconciler != nil {
		if r.Ledger == nil || r.Inconsistencies == nil {
			return nil, errors.New("the reconciliation job needs the ledger and a gauge")
		}
		if err := river.AddWorkerSafely(workers, &ReconciliationDueWorker{deps: r}); err != nil {
			return nil, err
		}
		periodic = append(periodic, reconciliationJob())
	}
	return periodic, nil
}

func (m *jobLog) Work(ctx context.Context, job *rivertype.JobRow, doInner func(context.Context) error) error {
	start := time.Now()
	err := doInner(ctx)
	attrs := []slog.Attr{
		slog.String(logkey.JobKind, job.Kind),
		slog.Int64(logkey.JobID, job.ID),
		slog.Int(logkey.JobAttempt, job.Attempt),
		slog.Int64(logkey.DurationMS, time.Since(start).Milliseconds()),
	}
	level, outcome := jobOutcome(err)
	attrs = append(attrs, slog.String(logkey.Outcome, outcome))
	if err != nil && level > slog.LevelInfo {
		attrs = append(attrs, slog.String(logkey.Error, err.Error()))
	}
	m.logger.LogAttrs(ctx, level, "job finished", attrs...)
	return err
}

// jobOutcome keeps a busy bank out of the error logs; a cancel is a definite no.
func jobOutcome(err error) (slog.Level, string) {
	var snoozed *rivertype.JobSnoozeError
	var cancelled *rivertype.JobCancelError
	switch {
	case err == nil:
		return slog.LevelInfo, "succeeded"
	case errors.As(err, &snoozed):
		return slog.LevelInfo, "snoozed"
	case errors.As(err, &cancelled):
		return slog.LevelWarn, "discarded"
	}
	return slog.LevelError, "retry"
}
