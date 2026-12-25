package jobs_test

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/jobs"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

// deliverer stands in for the webhook service: every delivery fails.
type deliverer struct {
	abandoned *atomic.Int64
}

func (d deliverer) Deliver(context.Context, uuid.UUID) error {
	return errors.New("endpoint answered 503")
}

func (d deliverer) Abandon(context.Context, uuid.UUID) error {
	d.abandoned.Add(1)
	return nil
}

// delivered stands in for a webhook service whose endpoint answers 2xx.
type delivered struct{}

func (delivered) Deliver(context.Context, uuid.UUID) error { return nil }
func (delivered) Abandon(context.Context, uuid.UUID) error { return nil }

// observations is how many values h recorded.
func observations(tb testing.TB, h prometheus.Histogram) uint64 {
	tb.Helper()
	registry := prometheus.NewRegistry()
	require.NoError(tb, registry.Register(h))
	families, err := registry.Gather()
	require.NoError(tb, err)
	require.Len(tb, families, 1)
	return families[0].GetMetric()[0].GetHistogram().GetSampleCount()
}

func TestWebhookRequestedWorker_MeasuresTheDelayOfAFirstTryThatDelivers(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		webhooks  jobs.WebhookDeliverer
		wantEvent river.EventKind
		want      uint64
	}{
		{name: "delivered", webhooks: delivered{}, wantEvent: river.EventKindJobCompleted, want: 1},
		{name: "refused", webhooks: deliverer{abandoned: &atomic.Int64{}}, wantEvent: river.EventKindJobFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			db := testkit.Postgres(t).Connect(t)
			delays := jobs.NewDelays()
			client, err := jobs.NewClient(db.Pool(), slog.New(slog.DiscardHandler), jobs.Config{Concurrency: 1, SoftStopTimeout: time.Second},
				jobs.Workers{Webhooks: tt.webhooks, Delays: delays})
			require.NoError(t, err)
			events, cancel := client.Subscribe(tt.wantEvent)
			defer cancel()
			_, err = client.Insert(t.Context(), jobs.WebhookRequestedArgs{DeliveryID: ids.New()}, &river.InsertOpts{MaxAttempts: 1})
			require.NoError(t, err)

			require.NoError(t, client.Start(t.Context()))
			t.Cleanup(func() { _ = client.Stop(context.WithoutCancel(t.Context())) })

			select {
			case <-events:
			case <-time.After(30 * time.Second):
				t.Fatal("the job did not run")
			}
			require.Equal(t, tt.want, observations(t, delays.Webhook))
		})
	}
}

func TestWebhookRequestedWorker_GivesUpOnTheLastAttempt(t *testing.T) {
	t.Parallel()
	db := testkit.Postgres(t).Connect(t)
	abandoned := &atomic.Int64{}
	client, err := jobs.NewClient(db.Pool(), slog.New(slog.DiscardHandler), jobs.Config{Concurrency: 1, SoftStopTimeout: time.Second},
		jobs.Workers{Webhooks: deliverer{abandoned: abandoned}})
	require.NoError(t, err)
	failed, cancel := client.Subscribe(river.EventKindJobFailed)
	defer cancel()
	_, err = client.Insert(t.Context(), jobs.WebhookRequestedArgs{DeliveryID: ids.New()}, &river.InsertOpts{MaxAttempts: 1})
	require.NoError(t, err)

	require.NoError(t, client.Start(t.Context()))
	t.Cleanup(func() { _ = client.Stop(context.WithoutCancel(t.Context())) })

	select {
	case got := <-failed:
		require.Equal(t, rivertype.JobStateDiscarded, got.Job.State)
	case <-time.After(30 * time.Second):
		t.Fatal("the job did not run")
	}
	require.Equal(t, int64(1), abandoned.Load())
}

func TestWebhookRequestedWorker_RetriesOnTheSvixSchedule(t *testing.T) {
	t.Parallel()
	attempted := time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC)
	tests := []struct {
		name    string
		attempt int
		want    time.Duration
	}{
		{name: "after the first try", attempt: 1, want: 5 * time.Second},
		{name: "after the fourth", attempt: 4, want: 2 * time.Hour},
		{name: "after the seventh", attempt: 7, want: 10 * time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := &jobs.WebhookRequestedWorker{}

			got := w.NextRetry(&river.Job[jobs.WebhookRequestedArgs]{JobRow: &rivertype.JobRow{Attempt: tt.attempt, AttemptedAt: &attempted}})

			require.Equal(t, attempted.Add(tt.want), got)
		})
	}
	require.Equal(t, 8, jobs.WebhookRequestedArgs{}.InsertOpts().MaxAttempts, "a first try and seven retries, about 27 hours")
	never := (&jobs.WebhookRequestedWorker{}).NextRetry(&river.Job[jobs.WebhookRequestedArgs]{JobRow: &rivertype.JobRow{Attempt: 1}})
	require.True(t, never.IsZero(), "without an attempt time River's own policy decides")
}

func TestLateEvents_RefusesBeforeItIsAttached(t *testing.T) {
	t.Parallel()

	err := (&jobs.LateEvents{}).WebhookRequested(t.Context(), nil, ids.New())

	require.ErrorContains(t, err, "before the River client was attached")
}
