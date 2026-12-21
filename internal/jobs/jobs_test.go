package jobs_test

import (
	"bytes"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/jobs"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
	"github.com/ndgkhoa/digital-wallet-api/internal/transfer"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestEvents_AreInsertedWithTheTransactionAndWorked(t *testing.T) {
	t.Parallel()
	db := testkit.Postgres(t).Connect(t)
	logs := &syncBuffer{}
	logger := slog.New(slog.NewJSONHandler(logs, nil))
	inserter, err := jobs.NewClient(db.Pool(), logger, jobs.Config{})
	require.NoError(t, err)
	events := jobs.NewEvents(inserter)
	event := transfer.CompletedEvent{TransferID: ids.New(), Reference: "TRF-ABCDEFGHIJ", Amount: 1_000, Currency: "VND", CreatedAt: time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC)}

	rolledBack := db.InTx(t.Context(), func(tx pgx.Tx) error {
		require.NoError(t, events.TransferCompleted(t.Context(), tx, event))
		return pgx.ErrTxClosed
	})
	require.ErrorIs(t, rolledBack, pgx.ErrTxClosed)
	require.NoError(t, db.InTx(t.Context(), func(tx pgx.Tx) error {
		return events.TransferCompleted(t.Context(), tx, event)
	}))

	worker, err := jobs.NewClient(db.Pool(), logger, jobs.Config{Concurrency: 2, SoftStopTimeout: time.Second})
	require.NoError(t, err)
	completed, cancel := worker.Subscribe(river.EventKindJobCompleted)
	defer cancel()
	require.NoError(t, worker.Start(t.Context()))
	t.Cleanup(func() { _ = worker.Stop(t.Context()) })

	select {
	case got := <-completed:
		require.Equal(t, "transfer.completed", got.Job.Kind)
		require.Equal(t, rivertype.JobStateCompleted, got.Job.State)
	case <-time.After(10 * time.Second):
		t.Fatal("the job was not worked")
	}
	var count int
	require.NoError(t, db.Pool().QueryRow(t.Context(), "SELECT count(*) FROM river_job").Scan(&count))
	require.Equal(t, 1, count, "the rolled-back insert left no job")
	require.Eventually(t, func() bool { return bytes.Contains([]byte(logs.String()), []byte(`"job.kind":"transfer.completed"`)) }, 5*time.Second, 50*time.Millisecond)
}

func TestNewClient_Rejects(t *testing.T) {
	t.Parallel()
	_, err := jobs.NewClient(nil, slog.New(slog.DiscardHandler), jobs.Config{})
	require.Error(t, err)
	db := testkit.Postgres(t).Connect(t)
	_, err = jobs.NewClient(db.Pool(), slog.New(slog.DiscardHandler), jobs.Config{Concurrency: -1})
	require.Error(t, err)
}
