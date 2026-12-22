package jobs_test

import (
	"context"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/ndgkhoa/digital-wallet-api/internal/jobs"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

// TestClient_LinksAJobToTheTraceThatInsertedIt swaps the global tracer provider, so it does not run in parallel.
//
//nolint:paralleltest // the global tracer provider and propagator are process-wide
func TestClient_LinksAJobToTheTraceThatInsertedIt(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	previous, previousPropagator := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	otel.SetTracerProvider(provider)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() { otel.SetTracerProvider(previous); otel.SetTextMapPropagator(previousPropagator) })
	db := testkit.Postgres(t).Connect(t)
	client, err := jobs.NewClient(db.Pool(), slog.New(slog.DiscardHandler), jobs.Config{Concurrency: 1, SoftStopTimeout: time.Second},
		jobs.Workers{Holds: expirer{calls: &atomic.Int64{}}})
	require.NoError(t, err)
	completed, cancel := client.Subscribe(river.EventKindJobCompleted)
	defer cancel()
	ctx, parent := provider.Tracer("test").Start(t.Context(), "http request")

	_, err = client.Insert(ctx, jobs.HoldsExpiredArgs{}, nil)
	require.NoError(t, err)
	parent.End()
	require.NoError(t, client.Start(t.Context()))
	t.Cleanup(func() { _ = client.Stop(context.WithoutCancel(t.Context())) })

	var linked bool
	deadline := time.After(30 * time.Second)
	for !linked {
		select {
		case <-completed:
		case <-deadline:
			t.Fatal("no work span links to the trace that inserted the job")
		}
		for _, span := range recorder.Ended() {
			for _, link := range span.Links() {
				if span.Name() == "river.work/hold.expired" && link.SpanContext.TraceID() == parent.SpanContext().TraceID() {
					linked = true
				}
			}
		}
	}
}
