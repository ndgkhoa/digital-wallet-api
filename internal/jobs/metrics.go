package jobs

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
)

// Kinds lists every job kind, so a metric reports zero for one with no jobs.
var Kinds = []string{
	TransferCompletedArgs{}.Kind(), DepositReportedArgs{}.Kind(), WebhookRequestedArgs{}.Kind(),
	WithdrawalRequestedArgs{}.Kind(), WithdrawalReportedArgs{}.Kind(),
	HoldsExpiredArgs{}.Kind(), ReconciliationDueArgs{}.Kind(),
}

// States are the states worth watching: waiting, retrying and given up.
var States = []string{"available", "retryable", "discarded"}

// Queued counts a kind's jobs in a state and when the oldest became due.
type Queued struct {
	Kind        string
	State       string
	Count       int64
	OldestDueAt time.Time
}

// Delays measure the waits the webhook and withdrawal objectives are about.
type Delays struct {
	Webhook    prometheus.Histogram
	Withdrawal prometheus.Histogram
}

func NewDelays() Delays {
	return Delays{
		Webhook: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "wallet_webhook_delivery_delay_seconds",
			Help:    "From a delivery's job being queued to the endpoint's 2xx, for deliveries the first try delivered.",
			Buckets: []float64{1, 5, 15, 30, 60, 120, 300},
		}),
		Withdrawal: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "wallet_funding_withdrawal_report_delay_seconds",
			Help:    "From the bank's callback on a withdrawal to the withdrawal's final state.",
			Buckets: []float64{10, 60, 300, 900, 1800, 3600},
		}),
	}
}

// Backlog reads River's table directly, as River's UI does; its API has no counts.
func Backlog(ctx context.Context, pool *pgxpool.Pool) ([]Queued, error) {
	rows, err := pool.Query(ctx, `
		SELECT kind, state::text, count(*), min(scheduled_at)
		FROM river_job WHERE state IN ('available', 'retryable', 'discarded')
		GROUP BY kind, state`)
	if err != nil {
		return nil, fmt.Errorf("read the job backlog: %w", err)
	}
	defer rows.Close()
	var out []Queued
	for rows.Next() {
		var q Queued
		if err := rows.Scan(&q.Kind, &q.State, &q.Count, &q.OldestDueAt); err != nil {
			return nil, fmt.Errorf("read the job backlog: %w", err)
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

func (d Delays) Collectors() []prometheus.Collector {
	return []prometheus.Collector{d.Webhook, d.Withdrawal}
}

// observeSince skips a nil histogram: a client that only inserts measures nothing.
func observeSince(h prometheus.Histogram, from time.Time) {
	if h != nil {
		h.Observe(time.Since(from).Seconds())
	}
}
