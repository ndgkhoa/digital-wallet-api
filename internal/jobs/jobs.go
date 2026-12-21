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

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry/logkey"
)

type Config struct {
	// Concurrency of zero makes an insert-only client.
	Concurrency     int
	SoftStopTimeout time.Duration
}

// Workers hold worker dependencies; a nil one leaves its kind unregistered.
type Workers struct {
	Deposits DepositConfirmer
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
	if err := river.AddWorkerSafely(workers, &TransferCompletedWorker{}); err != nil {
		return nil, err
	}
	if deps.Deposits != nil {
		if err := river.AddWorkerSafely(workers, &DepositReportedWorker{deposits: deps.Deposits}); err != nil {
			return nil, err
		}
	}
	config := &river.Config{
		Logger:          logger,
		Workers:         workers,
		Middleware:      []rivertype.Middleware{&jobLog{logger: logger}},
		SoftStopTimeout: cfg.SoftStopTimeout,
	}
	if cfg.Concurrency > 0 {
		config.Queues = map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: cfg.Concurrency}}
	}
	return river.NewClient(riverpgxv5.New(pool), config)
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
	level := slog.LevelInfo
	if err != nil {
		level = slog.LevelError
		attrs = append(attrs, slog.String(logkey.Error, err.Error()))
	}
	m.logger.LogAttrs(ctx, level, "job finished", attrs...)
	return err
}
