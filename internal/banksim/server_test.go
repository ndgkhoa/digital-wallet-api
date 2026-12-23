package banksim_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/bank"
	"github.com/ndgkhoa/digital-wallet-api/internal/banksim"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

var secret = []byte("callback-secret")

type simulator struct {
	url    string
	events chan banksim.Event
	clock  *testkit.Clock
}

// newSimulator starts the bank and a receiver that checks every callback's signature.
func newSimulator(tb testing.TB) simulator {
	tb.Helper()
	clk := testkit.NewClock(time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC))
	events := make(chan banksim.Event, 10)
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if err := bank.VerifySignature(secret, r.Header.Get(bank.SignatureHeader), body, clk.Now(), 5*time.Minute); err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		var event banksim.Event
		_ = json.Unmarshal(body, &event)
		events <- event
	}))
	tb.Cleanup(receiver.Close)
	location, err := time.LoadLocation("Asia/Ho_Chi_Minh")
	require.NoError(tb, err)
	server := banksim.NewServer(banksim.New(clk, location), banksim.Config{CallbackURL: receiver.URL, Secret: secret, SettleAfter: time.Millisecond}, clk, slog.New(slog.DiscardHandler))
	api := httptest.NewServer(server.Handler())
	tb.Cleanup(func() { api.Close(); server.Close() })
	return simulator{url: api.URL, events: events, clock: clk}
}

// do returns the status code and the decoded transaction, closing the response itself.
func (s simulator) do(tb testing.TB, method, path, faults, key string, body any) (int, banksim.Transaction) {
	tb.Helper()
	raw, err := json.Marshal(body)
	require.NoError(tb, err)
	request, err := http.NewRequestWithContext(tb.Context(), method, s.url+path, bytes.NewReader(raw))
	require.NoError(tb, err)
	request.Header.Set(banksim.FaultHeader, faults)
	request.Header.Set("Idempotency-Key", key)
	response, err := http.DefaultClient.Do(request)
	require.NoError(tb, err)
	defer func() { _ = response.Body.Close() }()
	var t banksim.Transaction
	_ = json.NewDecoder(response.Body).Decode(&t)
	return response.StatusCode, t
}

func (s simulator) payout(tb testing.TB, faults, key, reference string) (int, banksim.Transaction) {
	tb.Helper()
	return s.do(tb, http.MethodPost, "/v1/payouts", faults, key, map[string]any{
		"reference": reference, "account_number": "0123456789", "amount": 100_000, "currency": "VND",
	})
}

func (s simulator) event(tb testing.TB) banksim.Event {
	tb.Helper()
	select {
	case event := <-s.events:
		return event
	case <-time.After(5 * time.Second):
		tb.Fatal("no callback arrived")
		return banksim.Event{}
	}
}

func TestPayout_SettlesAndCallsBackOnce(t *testing.T) {
	t.Parallel()
	s := newSimulator(t)

	status, first := s.payout(t, "", "key-1", "WDR-1")
	_, again := s.payout(t, "", "key-1", "WDR-1")
	event := s.event(t)

	require.Equal(t, http.StatusAccepted, status)
	require.Equal(t, banksim.StatusProcessing, first.Status)
	require.Equal(t, first.ID, again.ID, "the same key returns the same payout")
	require.Equal(t, "payout.succeeded", event.Type)
	require.Equal(t, int64(100_000), event.Transaction.Amount)
	_, found := s.do(t, http.MethodGet, "/v1/payouts?reference=WDR-1", "", "", nil)
	require.Equal(t, banksim.StatusSucceeded, found.Status)
	require.Empty(t, s.events, "no second callback")
}

func TestPayout_Faults(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		faults     string
		wantStatus int
		wantEvents []string
		wantAmount int64
	}{
		{name: "reply lost after the work", faults: "error-after=503", wantStatus: http.StatusServiceUnavailable, wantEvents: []string{"payout.succeeded"}, wantAmount: 100_000},
		{name: "rejected by the bank", faults: "reject", wantStatus: http.StatusAccepted, wantEvents: []string{"payout.failed"}, wantAmount: 100_000},
		{name: "callback twice", faults: "duplicate-callback", wantStatus: http.StatusAccepted, wantEvents: []string{"payout.succeeded", "payout.succeeded"}, wantAmount: 100_000},
		{name: "wrong amount", faults: "wrong-amount", wantStatus: http.StatusAccepted, wantEvents: []string{"payout.succeeded"}, wantAmount: 100_001},
		{name: "slow answer", faults: "delay=20ms", wantStatus: http.StatusAccepted, wantEvents: []string{"payout.succeeded"}, wantAmount: 100_000},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := newSimulator(t)

			status, _ := s.payout(t, tt.faults, "key-1", "WDR-1")

			require.Equal(t, tt.wantStatus, status)
			for _, want := range tt.wantEvents {
				event := s.event(t)
				require.Equal(t, want, event.Type)
				require.Equal(t, tt.wantAmount, event.Transaction.Amount)
			}
		})
	}
}

func TestPayout_RefusedRequestsLeaveNoRecord(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		faults     string
		wantStatus int
	}{
		{name: "error before the work", faults: "error=503", wantStatus: http.StatusServiceUnavailable},
		{name: "unknown fault", faults: "meteor", wantStatus: http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := newSimulator(t)

			status, _ := s.payout(t, tt.faults, "key-1", "WDR-1")

			require.Equal(t, tt.wantStatus, status)
			lookup, _ := s.do(t, http.MethodGet, "/v1/payouts?reference=WDR-1", "", "", nil)
			require.Equal(t, http.StatusNotFound, lookup)
			require.Empty(t, s.events)
		})
	}
}

func TestDeposit_CallsBackAndAppearsInTheSettlementFile(t *testing.T) {
	t.Parallel()
	s := newSimulator(t)

	status, deposit := s.do(t, http.MethodPost, "/v1/deposits", "", "", map[string]any{"reference": "DEP-ABC", "amount": 250_000, "currency": "VND"})
	event := s.event(t)

	require.Equal(t, http.StatusCreated, status)
	require.Equal(t, "deposit.received", event.Type)
	require.Equal(t, deposit, event.Transaction)
	_, found := s.do(t, http.MethodGet, "/v1/transactions/"+deposit.ID, "", "", nil)
	require.Equal(t, deposit, found)
	csv := s.settlementFile(t, "2026-12-21")
	require.Contains(t, string(csv), "2026-12-21,"+deposit.ID+",deposit,DEP-ABC,250000,VND")
	require.True(t, strings.HasPrefix(string(csv), "settled_on,bank_id,type,reference,amount,currency\n"))
}

func TestServer_CloseDropsLateCallbacks(t *testing.T) {
	t.Parallel()
	s := newSimulator(t)

	status, _ := s.payout(t, "late-callback=1h", "key-1", "WDR-1")

	require.Equal(t, http.StatusAccepted, status)
	require.Empty(t, s.events)
}

func (s simulator) settlementFile(tb testing.TB, date string) []byte {
	tb.Helper()
	request, err := http.NewRequestWithContext(tb.Context(), http.MethodGet, s.url+"/v1/settlements/"+date, nil)
	require.NoError(tb, err)
	response, err := http.DefaultClient.Do(request)
	require.NoError(tb, err)
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	require.NoError(tb, err)
	return body
}

func TestServer_RejectsMalformedRequests(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		method string
		path   string
		faults string
		body   any
	}{
		{name: "payout without an account", method: http.MethodPost, path: "/v1/payouts", body: map[string]any{"reference": "WDR-1", "amount": 1}},
		{name: "deposit without a reference", method: http.MethodPost, path: "/v1/deposits", body: map[string]any{"amount": 1}},
		{name: "deposit with an unknown fault", method: http.MethodPost, path: "/v1/deposits", faults: "meteor", body: map[string]any{"reference": "DEP-1", "amount": 1}},
		{name: "payout lookup with an unknown fault", method: http.MethodGet, path: "/v1/payouts?reference=WDR-1", faults: "meteor"},
		{name: "transaction lookup with an unknown fault", method: http.MethodGet, path: "/v1/transactions/DP1", faults: "meteor"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := newSimulator(t)

			status, _ := s.do(t, tt.method, tt.path, tt.faults, "key-1", tt.body)

			require.Equal(t, http.StatusBadRequest, status)
		})
	}
}

func TestSettlementFile_Faults(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		faults    string
		wantToday int
		wantNext  int
		renumbers bool
	}{
		{name: "no fault", wantToday: 1},
		{name: "settled the next day", faults: "settle-next-day", wantNext: 1},
		{name: "left out of the file", faults: "omit-from-file"},
		{name: "listed twice", faults: "duplicate-in-file", wantToday: 2},
		{name: "listed under another ID", faults: "renumber-in-file", wantToday: 1, renumbers: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := newSimulator(t)

			_, deposit := s.do(t, http.MethodPost, "/v1/deposits", tt.faults, "", map[string]any{"reference": "DEP-ABC", "amount": 250_000, "currency": "VND"})
			today := strings.Count(string(s.settlementFile(t, "2026-12-21")), ",deposit,DEP-ABC,")
			next := strings.Count(string(s.settlementFile(t, "2026-12-22")), ",deposit,DEP-ABC,")
			listed := strings.Contains(string(s.settlementFile(t, "2026-12-21")), deposit.ID)

			require.Equal(t, tt.wantToday, today)
			require.Equal(t, tt.wantNext, next)
			require.Equal(t, tt.wantToday > 0 && !tt.renumbers, listed)
		})
	}
}

func TestSettlementFile_KeepsThePayoutFaultsUntilItSettles(t *testing.T) {
	t.Parallel()
	s := newSimulator(t)

	_, payout := s.payout(t, "settle-next-day,no-callback", "key-1", "WDR-1")
	require.Eventually(t, func() bool {
		_, found := s.do(t, http.MethodGet, "/v1/transactions/"+payout.ID, "", "", nil)
		return found.Status == banksim.StatusSucceeded
	}, 5*time.Second, 5*time.Millisecond)

	require.Contains(t, string(s.settlementFile(t, "2026-12-22")), payout.ID+",payout,WDR-1,100000,VND")
	require.NotContains(t, string(s.settlementFile(t, "2026-12-21")), payout.ID)
	require.Empty(t, s.events, "no callback was asked for")
}

func TestDeposit_NoCallback(t *testing.T) {
	t.Parallel()
	s := newSimulator(t)

	status, deposit := s.do(t, http.MethodPost, "/v1/deposits", "no-callback", "", map[string]any{"reference": "DEP-ABC", "amount": 250_000, "currency": "VND"})

	require.Equal(t, http.StatusCreated, status)
	require.Contains(t, string(s.settlementFile(t, "2026-12-21")), deposit.ID)
	require.Empty(t, s.events)
}

func TestTotals_CountDepositsAndPaidPayouts(t *testing.T) {
	t.Parallel()
	s := newSimulator(t)
	s.do(t, http.MethodPost, "/v1/deposits", "", "", map[string]any{"reference": "DEP-ABC", "amount": 250_000, "currency": "VND"})
	s.payout(t, "", "key-1", "WDR-1")
	s.payout(t, "reject", "key-2", "WDR-2")
	s.event(t)
	s.event(t)
	s.event(t)

	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, s.url+"/v1/totals", nil)
	require.NoError(t, err)
	response, err := http.DefaultClient.Do(request)
	require.NoError(t, err)
	defer func() { _ = response.Body.Close() }()
	var got banksim.Totals
	require.NoError(t, json.NewDecoder(response.Body).Decode(&got))

	require.Equal(t, banksim.Totals{Deposited: 250_000, PaidOut: 100_000}, got, "the refused payout paid nothing")
}

func TestCallback_RetriesUntilTheWalletAnswers(t *testing.T) {
	t.Parallel()
	clk := testkit.NewClock(time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC))
	attempts := &atomic.Int32{}
	delivered := make(chan struct{}, 1)
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if attempts.Add(1) < 3 {
			http.Error(w, "restarting", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		delivered <- struct{}{}
	}))
	t.Cleanup(receiver.Close)
	server := banksim.NewServer(banksim.New(clk, time.UTC), banksim.Config{CallbackURL: receiver.URL, Secret: secret}, clk, slog.New(slog.DiscardHandler))
	api := httptest.NewServer(server.Handler())
	t.Cleanup(func() { api.Close(); server.Close() })
	s := simulator{url: api.URL, clock: clk}

	status, _ := s.do(t, http.MethodPost, "/v1/deposits", "", "", map[string]any{"reference": "DEP-ABC", "amount": 1, "currency": "VND"})

	require.Equal(t, http.StatusCreated, status)
	select {
	case <-delivered:
	case <-time.After(10 * time.Second):
		t.Fatal("the callback was not retried")
	}
	require.Equal(t, int32(3), attempts.Load())
}
