package jobs_test

import (
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/jobs"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
	"github.com/ndgkhoa/digital-wallet-api/internal/transfer"
)

func TestBacklog_CountsJobsNoWorkerHasTaken(t *testing.T) {
	t.Parallel()
	db := testkit.Postgres(t).Connect(t)
	inserter, err := jobs.NewClient(db.Pool(), slog.New(slog.DiscardHandler), jobs.Config{}, jobs.Workers{})
	require.NoError(t, err)
	events := jobs.NewEvents(inserter)
	for range 2 {
		event := transfer.CompletedEvent{TransferID: ids.New(), Reference: "TRF-ABCDEFGHIJ", Amount: 1_000, Currency: "VND", CreatedAt: time.Date(2026, 12, 24, 3, 0, 0, 0, time.UTC)}
		require.NoError(t, db.InTx(t.Context(), func(tx pgx.Tx) error { return events.TransferCompleted(t.Context(), tx, event) }))
	}

	got, err := jobs.Backlog(t.Context(), db.Pool())

	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, "transfer.completed", got[0].Kind)
	require.Equal(t, "available", got[0].State)
	require.Equal(t, int64(2), got[0].Count)
	require.False(t, got[0].OldestDueAt.IsZero())
}
