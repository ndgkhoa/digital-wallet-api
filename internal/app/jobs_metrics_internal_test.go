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

	"github.com/ndgkhoa/digital-wallet-api/internal/jobs"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

func TestJobsCollector_ReportsEachKindAndTheOldestWait(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 24, 3, 0, 0, 0, time.UTC)
	read := func(context.Context) ([]jobs.Queued, error) {
		return []jobs.Queued{
			{Kind: "webhook.requested", State: "available", Count: 3, OldestDueAt: now.Add(-90 * time.Second)},
			{Kind: "webhook.requested", State: "discarded", Count: 1, OldestDueAt: now.Add(-time.Hour)},
		}, nil
	}
	collector := newJobsCollector(read, testkit.NewClock(now))

	require.Equal(t, len(jobs.Kinds)*(len(jobs.States)+1), testutil.CollectAndCount(collector))
	require.NoError(t, testutil.CollectAndCompare(collector, strings.NewReader(`
# HELP wallet_job_oldest_waiting_seconds How long the oldest job due to run has waited for a worker, by kind.
# TYPE wallet_job_oldest_waiting_seconds gauge
wallet_job_oldest_waiting_seconds{kind="deposit.reported"} 0
wallet_job_oldest_waiting_seconds{kind="hold.expired"} 0
wallet_job_oldest_waiting_seconds{kind="reconciliation.due"} 0
wallet_job_oldest_waiting_seconds{kind="transfer.completed"} 0
wallet_job_oldest_waiting_seconds{kind="webhook.requested"} 90
wallet_job_oldest_waiting_seconds{kind="withdrawal.reported"} 0
wallet_job_oldest_waiting_seconds{kind="withdrawal.requested"} 0
`), "wallet_job_oldest_waiting_seconds"))
	require.NoError(t, testutil.CollectAndCompare(collector, strings.NewReader(`
# HELP wallet_jobs Jobs waiting to run, waiting to retry or discarded (kept a week), by kind and state.
# TYPE wallet_jobs gauge
wallet_jobs{kind="deposit.reported",state="available"} 0
wallet_jobs{kind="deposit.reported",state="discarded"} 0
wallet_jobs{kind="deposit.reported",state="retryable"} 0
wallet_jobs{kind="hold.expired",state="available"} 0
wallet_jobs{kind="hold.expired",state="discarded"} 0
wallet_jobs{kind="hold.expired",state="retryable"} 0
wallet_jobs{kind="reconciliation.due",state="available"} 0
wallet_jobs{kind="reconciliation.due",state="discarded"} 0
wallet_jobs{kind="reconciliation.due",state="retryable"} 0
wallet_jobs{kind="transfer.completed",state="available"} 0
wallet_jobs{kind="transfer.completed",state="discarded"} 0
wallet_jobs{kind="transfer.completed",state="retryable"} 0
wallet_jobs{kind="webhook.requested",state="available"} 3
wallet_jobs{kind="webhook.requested",state="discarded"} 1
wallet_jobs{kind="webhook.requested",state="retryable"} 0
wallet_jobs{kind="withdrawal.reported",state="available"} 0
wallet_jobs{kind="withdrawal.reported",state="discarded"} 0
wallet_jobs{kind="withdrawal.reported",state="retryable"} 0
wallet_jobs{kind="withdrawal.requested",state="available"} 0
wallet_jobs{kind="withdrawal.requested",state="discarded"} 0
wallet_jobs{kind="withdrawal.requested",state="retryable"} 0
`), "wallet_jobs"))
}

func TestJobsCollector_ReportsAFailedReadAsAnError(t *testing.T) {
	t.Parallel()
	read := func(context.Context) ([]jobs.Queued, error) { return nil, errors.New("database down") }
	registry := prometheus.NewRegistry()
	registry.MustRegister(newJobsCollector(read, testkit.NewClock(time.Date(2026, 12, 24, 3, 0, 0, 0, time.UTC))))

	_, err := registry.Gather()

	require.ErrorContains(t, err, "database down")
}
