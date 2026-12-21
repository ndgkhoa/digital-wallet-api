// Package jobs runs River jobs, inserted in the transaction that causes them.
package jobs

import (
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"
)

type Config struct {
	// Concurrency of zero makes an insert-only client.
	Concurrency     int
	SoftStopTimeout time.Duration
}

// NewClient registers all workers, so inserting an unknown kind fails fast.
func NewClient(pool *pgxpool.Pool, logger *slog.Logger, cfg Config) (*river.Client[pgx.Tx], error) {
	if pool == nil || logger == nil || cfg.Concurrency < 0 {
		return nil, errors.New("jobs need a pool, a logger and a concurrency of zero or more")
	}
	workers := river.NewWorkers()
	if err := river.AddWorkerSafely(workers, &TransferCompletedWorker{}); err != nil {
		return nil, err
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
