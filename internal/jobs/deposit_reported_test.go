package jobs_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/bank"
	"github.com/ndgkhoa/digital-wallet-api/internal/funding"
	"github.com/ndgkhoa/digital-wallet-api/internal/jobs"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

// confirmer stands in for the bank and the ledger, by transaction ID.
type confirmer map[string]error

func (c confirmer) Confirm(_ context.Context, id string) (funding.Deposit, error) {
	return funding.Deposit{}, c[id]
}

func TestDepositReportedWorker_FinishesOnlyOnADefiniteAnswer(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		answer    error
		wantEvent river.EventKind
		wantFinal bool
	}{
		{name: "credited", wantEvent: river.EventKindJobCompleted, wantFinal: true},
		{name: "bank says no such deposit", answer: funding.ErrNotADeposit, wantEvent: river.EventKindJobCancelled, wantFinal: true},
		{name: "bank down", answer: bank.ErrUnavailable, wantEvent: river.EventKindJobFailed, wantFinal: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			db := testkit.Postgres(t).Connect(t)
			client, err := jobs.NewClient(db.Pool(), slog.New(slog.DiscardHandler),
				jobs.Config{Concurrency: 1, SoftStopTimeout: time.Second}, jobs.Workers{Deposits: confirmer{"DP1": tt.answer}})
			require.NoError(t, err)
			events, cancel := client.Subscribe(tt.wantEvent)
			defer cancel()
			require.NoError(t, db.InTx(t.Context(), func(tx pgx.Tx) error {
				return jobs.NewEvents(client).DepositReported(t.Context(), tx, "DP1")
			}))

			require.NoError(t, client.Start(t.Context()))
			t.Cleanup(func() { _ = client.Stop(context.WithoutCancel(t.Context())) })

			select {
			case got := <-events:
				require.Equal(t, "deposit.reported", got.Job.Kind)
				require.Equal(t, tt.wantFinal, got.Job.FinalizedAt != nil, "only a definite answer ends the job")
			case <-time.After(10 * time.Second):
				t.Fatal("the job was not worked")
			}
		})
	}
}

func TestDepositReported_IsUniqueByTransaction(t *testing.T) {
	t.Parallel()
	db := testkit.Postgres(t).Connect(t)
	client, err := jobs.NewClient(db.Pool(), slog.New(slog.DiscardHandler), jobs.Config{}, jobs.Workers{Deposits: confirmer{}})
	require.NoError(t, err)

	for range 2 {
		require.NoError(t, db.InTx(t.Context(), func(tx pgx.Tx) error {
			return jobs.NewEvents(client).DepositReported(t.Context(), tx, "DP1")
		}))
	}

	var count int
	require.NoError(t, db.Pool().QueryRow(t.Context(), "SELECT count(*) FROM river_job").Scan(&count))
	require.Equal(t, 1, count)
}

func TestDepositReported_NeedsTheWorkerRegistered(t *testing.T) {
	t.Parallel()
	db := testkit.Postgres(t).Connect(t)
	client, err := jobs.NewClient(db.Pool(), slog.New(slog.DiscardHandler), jobs.Config{}, jobs.Workers{})
	require.NoError(t, err)

	err = db.InTx(t.Context(), func(tx pgx.Tx) error {
		return jobs.NewEvents(client).DepositReported(t.Context(), tx, "DP1")
	})

	require.ErrorContains(t, err, "deposit.reported")
}
