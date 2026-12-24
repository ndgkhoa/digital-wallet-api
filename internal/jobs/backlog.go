package jobs

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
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
