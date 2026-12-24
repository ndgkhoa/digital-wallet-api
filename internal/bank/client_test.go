package bank_test

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/bank"
	"github.com/ndgkhoa/digital-wallet-api/internal/banksim"
	"github.com/ndgkhoa/digital-wallet-api/internal/funding"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

type harness struct {
	client   *bank.Client
	registry *prometheus.Registry
	hits     *atomic.Int64
	faults   *atomic.Value
}

// newHarness puts a simulated bank behind a proxy that counts requests and adds this test's faults.
func newHarness(tb testing.TB) harness {
	tb.Helper()
	clk := testkit.NewClock(time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC))
	receiver := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	tb.Cleanup(receiver.Close)
	sim := banksim.NewServer(banksim.New(clk, time.UTC), banksim.Config{CallbackURL: receiver.URL, Secret: []byte("s"), SettleAfter: time.Hour}, clk, slog.New(slog.DiscardHandler))
	hits, faults := &atomic.Int64{}, &atomic.Value{}
	faults.Store("")
	handler := sim.Handler()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		r.Header.Set(banksim.FaultHeader, faults.Load().(string))
		handler.ServeHTTP(w, r)
	}))
	tb.Cleanup(func() { api.Close(); sim.Close() })
	registry := prometheus.NewRegistry()
	client, err := bank.NewClient(bank.Config{
		BaseURL: api.URL, ConnectTimeout: time.Second, AttemptTimeout: 200 * time.Millisecond, MaxAttempts: 3,
		BackoffMin: time.Millisecond, BackoffMax: 5 * time.Millisecond, BreakerWindow: time.Minute, BreakerCooloff: time.Minute,
	}, registry, slog.New(slog.DiscardHandler))
	require.NoError(tb, err)
	return harness{client: client, registry: registry, hits: hits, faults: faults}
}

func payout(key string) funding.PayoutOrder {
	return funding.PayoutOrder{IdempotencyKey: key, Reference: "WDR-" + key, AccountNumber: "0123456789", Amount: 100_000, Currency: "VND"}
}

func TestClient_Payout(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		faults   string
		wantErr  error
		wantHits int64
	}{
		{name: "accepted", wantHits: 1},
		{name: "reply lost after the bank recorded it", faults: "error-after=503", wantErr: bank.ErrUnavailable, wantHits: 3},
		{name: "bank down", faults: "error=503", wantErr: bank.ErrUnavailable, wantHits: 3},
		{name: "slower than the attempt timeout", faults: "delay=1s", wantErr: bank.ErrUnavailable, wantHits: 3},
		{name: "refused", faults: "error=422", wantErr: bank.ErrRejected, wantHits: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			h.faults.Store(tt.faults)

			got, err := h.client.Payout(t.Context(), payout("key-1"))

			require.ErrorIs(t, err, tt.wantErr)
			require.Equal(t, tt.wantHits, h.hits.Load(), "4xx is never retried; the rest try three times")
			if tt.wantErr == nil {
				require.Equal(t, banksim.StatusProcessing, got.Status)
			}
		})
	}
}

func TestClient_PayoutRetryPaysOnce(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.faults.Store("error-after=503")
	_, err := h.client.Payout(t.Context(), payout("key-1"))
	require.ErrorIs(t, err, bank.ErrUnavailable)
	h.faults.Store("")

	first, lookupErr := h.client.PayoutByReference(t.Context(), "WDR-key-1")
	again, retryErr := h.client.Payout(t.Context(), payout("key-1"))

	require.NoError(t, lookupErr)
	require.NoError(t, retryErr)
	require.Equal(t, first.ID, again.ID, "the same key returns the payout the bank already recorded")
}

func TestClient_LookupsTryOnce(t *testing.T) {
	t.Parallel()
	h := newHarness(t)

	_, missing := h.client.PayoutByReference(t.Context(), "WDR-nothing")
	h.faults.Store("error=503")
	_, down := h.client.Transaction(t.Context(), "DP1")

	require.ErrorIs(t, missing, bank.ErrNotFound)
	require.ErrorIs(t, down, bank.ErrUnavailable)
	require.Equal(t, int64(2), h.hits.Load())
}

func TestClient_BreakerStopsCallsToABankThatIsDown(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.faults.Store("error=503")
	for range 5 {
		_, err := h.client.Transaction(t.Context(), "DP1")
		require.ErrorIs(t, err, bank.ErrUnavailable)
	}

	_, err := h.client.Transaction(t.Context(), "DP1")

	require.ErrorIs(t, err, bank.ErrUnavailable)
	require.ErrorContains(t, err, "circuit breaker is open")
	require.Equal(t, int64(5), h.hits.Load(), "the open breaker answers without calling the bank")
	require.NoError(t, testutil.GatherAndCompare(h.registry, strings.NewReader(`
# HELP wallet_bank_calls_total Calls to the bank, by operation and result.
# TYPE wallet_bank_calls_total counter
wallet_bank_calls_total{operation="transaction_status",result="unavailable"} 6
# HELP wallet_bank_breaker_state State of the bank circuit breaker: 0 closed, 1 half-open, 2 open.
# TYPE wallet_bank_breaker_state gauge
wallet_bank_breaker_state 2
`), "wallet_bank_calls_total", "wallet_bank_breaker_state"))
}

func TestNewClient_Rejects(t *testing.T) {
	t.Parallel()

	registry := prometheus.NewRegistry()
	_, err := bank.NewClient(bank.Defaults("http://127.0.0.1:1"), registry, slog.New(slog.DiscardHandler))
	require.NoError(t, err)

	_, empty := bank.NewClient(bank.Config{}, prometheus.NewRegistry(), slog.New(slog.DiscardHandler))
	_, wiredTwice := bank.NewClient(bank.Defaults("http://127.0.0.1:1"), registry, slog.New(slog.DiscardHandler))

	require.ErrorContains(t, empty, "needs a base URL")
	require.ErrorContains(t, wiredTwice, "register bank metrics")
}

func TestClient_UnreadableReplyIsNotAnAnswer(t *testing.T) {
	t.Parallel()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html>gateway page</html>"))
	}))
	t.Cleanup(proxy.Close)
	client, err := bank.NewClient(bank.Defaults(proxy.URL), prometheus.NewRegistry(), slog.New(slog.DiscardHandler))
	require.NoError(t, err)

	_, lookup := client.Transaction(t.Context(), "DP1")
	_, payout := client.Payout(t.Context(), payout("key-1"))

	require.ErrorIs(t, lookup, bank.ErrUnavailable)
	require.ErrorIs(t, payout, bank.ErrUnavailable, "a 200 the client cannot read may still have paid; only a status query can tell")
}

func TestClient_SettlementFile(t *testing.T) {
	t.Parallel()
	h := newHarness(t)

	_, err := h.client.Payout(t.Context(), payout("k1"))
	require.NoError(t, err)
	file, err := h.client.SettlementFile(t.Context(), "2026-12-21")

	require.NoError(t, err)
	require.Equal(t, "settled_on,bank_id,type,reference,amount,currency\n", string(file), "nothing settled yet")
	require.NoError(t, testutil.GatherAndCompare(h.registry, strings.NewReader(`
# HELP wallet_bank_calls_total Calls to the bank, by operation and result.
# TYPE wallet_bank_calls_total counter
wallet_bank_calls_total{operation="payout",result="success"} 1
wallet_bank_calls_total{operation="settlement_file",result="success"} 1
`), "wallet_bank_calls_total"))
}

func TestClient_TooLongReplyIsNoAnswer(t *testing.T) {
	t.Parallel()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat(" ", 65<<10)))
	}))
	t.Cleanup(api.Close)
	client, err := bank.NewClient(bank.Defaults(api.URL), prometheus.NewRegistry(), slog.New(slog.DiscardHandler))
	require.NoError(t, err)

	_, err = client.Transaction(t.Context(), "DP1")

	require.ErrorIs(t, err, bank.ErrUnavailable)
}

func TestClient_SettlementFileUnavailable(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.faults.Store("error=503")

	_, err := h.client.SettlementFile(t.Context(), "2026-12-21")

	require.ErrorIs(t, err, bank.ErrUnavailable)
	require.Equal(t, int64(1), h.hits.Load(), "a download is not retried inside the call")
}
