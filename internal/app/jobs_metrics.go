package app

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/ndgkhoa/digital-wallet-api/internal/jobs"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
)

type backlogReader func(ctx context.Context) ([]jobs.Queued, error)

// jobsCollector reads River's queue per scrape: a job that waits, retries or is given up is otherwise silent.
type jobsCollector struct {
	read    backlogReader
	clock   clock.Clock
	count   *prometheus.Desc
	waiting *prometheus.Desc
}

func newJobsCollector(read backlogReader, clk clock.Clock) *jobsCollector {
	return &jobsCollector{
		read: read, clock: clk,
		count: prometheus.NewDesc("wallet_jobs",
			"Jobs waiting to run, waiting to retry or discarded (kept a week), by kind and state.", []string{"kind", "state"}, nil),
		waiting: prometheus.NewDesc("wallet_job_oldest_waiting_seconds",
			"How long the oldest job due to run has waited for a worker, by kind.", []string{"kind"}, nil),
	}
}

func backlogOf(pool *pgxpool.Pool) backlogReader {
	return func(ctx context.Context) ([]jobs.Queued, error) { return jobs.Backlog(ctx, pool) }
}

func (c *jobsCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.count
	ch <- c.waiting
}

// Collect reports a failed read as an error, never as a zero.
func (c *jobsCollector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), scrapeTimeout)
	defer cancel()
	rows, err := c.read(ctx)
	if err != nil {
		ch <- prometheus.NewInvalidMetric(c.count, err)
		return
	}
	byKey := make(map[[2]string]jobs.Queued, len(rows))
	for _, row := range rows {
		byKey[[2]string{row.Kind, row.State}] = row
	}
	now := c.clock.Now()
	for _, kind := range jobs.Kinds {
		for _, state := range jobs.States {
			ch <- prometheus.MustNewConstMetric(c.count, prometheus.GaugeValue, float64(byKey[[2]string{kind, state}].Count), kind, state)
		}
		var waited time.Duration
		if due, ok := byKey[[2]string{kind, "available"}]; ok && now.After(due.OldestDueAt) {
			waited = now.Sub(due.OldestDueAt)
		}
		ch <- prometheus.MustNewConstMetric(c.waiting, prometheus.GaugeValue, waited.Seconds(), kind)
	}
}
