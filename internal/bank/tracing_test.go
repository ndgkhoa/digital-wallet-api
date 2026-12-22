package bank_test

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/ndgkhoa/digital-wallet-api/internal/bank"
)

// TestClient_TracesEachCall swaps the global tracer provider, so it does not run in parallel.
//
//nolint:paralleltest // the global tracer provider and propagator are process-wide
func TestClient_TracesEachCall(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	previous, previousPropagator := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	otel.SetTracerProvider(provider)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() { otel.SetTracerProvider(previous); otel.SetTextMapPropagator(previousPropagator) })
	traceparent := &atomic.Value{}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		traceparent.Store(r.Header.Get("traceparent"))
		http.NotFound(w, r)
	}))
	t.Cleanup(api.Close)
	client, err := bank.NewClient(bank.Defaults(api.URL), prometheus.NewRegistry(), slog.New(slog.DiscardHandler))
	require.NoError(t, err)

	_, err = client.Transaction(t.Context(), "DP1")

	require.ErrorIs(t, err, bank.ErrNotFound)
	require.NotEmpty(t, traceparent.Load(), "the bank receives our trace context")
	var call sdktrace.ReadOnlySpan
	for _, span := range recorder.Ended() {
		if span.Name() == "bank.transaction_status" {
			call = span
		}
	}
	require.NotNil(t, call)
	require.Equal(t, codes.Error, call.Status().Code)
	require.Equal(t, "not_found", call.Status().Description)
}
