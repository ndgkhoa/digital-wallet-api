package jobs_test

import (
	"context"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/jobs"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

// expirer stands in for the hold service: it releases a fixed number of holds per call.
type expirer struct {
	released int
	calls    *atomic.Int64
}

func (e expirer) ReleaseExpired(context.Context, int) (int, error) {
	e.calls.Add(1)
	return e.released, nil
}

func TestHoldsExpiredWorker_RunsOnStartAndDrainsABacklog(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		released  int
		wantEvent river.EventKind
	}{
		{name: "nothing left", released: 0, wantEvent: river.EventKindJobCompleted},
		{name: "a full batch", released: 100, wantEvent: river.EventKindJobSnoozed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			db := testkit.Postgres(t).Connect(t)
			calls := &atomic.Int64{}
			client, err := jobs.NewClient(db.Pool(), slog.New(slog.DiscardHandler),
				jobs.Config{Concurrency: 1, SoftStopTimeout: time.Second}, jobs.Workers{Holds: expirer{released: tt.released, calls: calls}})
			require.NoError(t, err)
			events, cancel := client.Subscribe(tt.wantEvent)
			defer cancel()

			require.NoError(t, client.Start(t.Context()))
			t.Cleanup(func() { _ = client.Stop(context.WithoutCancel(t.Context())) })

			select {
			case got := <-events:
				require.Equal(t, "hold.expired", got.Job.Kind)
			case <-time.After(30 * time.Second):
				t.Fatal("the periodic job did not run on start")
			}
			require.Positive(t, calls.Load())
		})
	}
}
