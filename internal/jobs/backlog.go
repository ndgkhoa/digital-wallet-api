package jobs

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Kinds are every job kind the workers run, so a metric can report zero for a kind with no jobs.
var Kinds = []string{
	TransferCompletedArgs{}.Kind(), DepositReportedArgs{}.Kind(), WebhookRequestedArgs{}.Kind(),
	WithdrawalRequestedArgs{}.Kind(), WithdrawalReportedArgs{}.Kind(),
	HoldsExpiredArgs{}.Kind(), ReconciliationDueArgs{}.Kind(),
}

// States are the job states worth watching: waiting to run, waiting to retry, and given up.
var States = []string{"available", "retryable", "discarded"}

// Queued is how many jobs of a kind are in a state, and when the oldest became due.
type Queued struct {
	Kind        string
	State       string
	Count       int64
	OldestDueAt time.Time
}

// Backlog reads River's job table directly, as River's own UI does; River's API has no counts.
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
