package banksim

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/ndgkhoa/digital-wallet-api/internal/bank"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry/logkey"
)

const (
	maxBody = 16 << 10
	// callbackAttempts and callbackFirstRetry give a restarting wallet about 15 s to come back.
	callbackAttempts   = 6
	callbackFirstRetry = 500 * time.Millisecond
)

// Config says where callbacks go, how they are signed and how long a payout takes.
type Config struct {
	CallbackURL string
	Secret      []byte
	SettleAfter time.Duration
}

// Server is the bank's HTTP API; Close stops the callbacks it still owes.
type Server struct {
	bank   *Bank
	cfg    Config
	clock  clock.Clock
	logger *slog.Logger
	client *http.Client
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

type payoutRequest struct {
	Reference     string `json:"reference"`
	AccountNumber string `json:"account_number"`
	Amount        int64  `json:"amount"`
	Currency      string `json:"currency"`
}

// Event is the body of a callback.
type Event struct {
	Type        string      `json:"type"`
	Transaction Transaction `json:"transaction"`
}

func NewServer(b *Bank, cfg Config, clk clock.Clock, logger *slog.Logger) *Server {
	ctx, cancel := context.WithCancel(context.Background())
	return &Server{bank: b, cfg: cfg, clock: clk, logger: logger, client: &http.Client{Timeout: 5 * time.Second}, ctx: ctx, cancel: cancel}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/payouts", s.createPayout)
	mux.HandleFunc("GET /v1/payouts", s.payoutByReference)
	mux.HandleFunc("GET /v1/transactions/{id}", s.transaction)
	mux.HandleFunc("POST /v1/deposits", s.createDeposit)
	mux.HandleFunc("GET /v1/settlements/{date}", s.settlement)
	mux.HandleFunc("GET /v1/totals", s.totals)
	return mux
}

// Close cancels late callbacks and waits for those in flight.
func (s *Server) Close() {
	s.cancel()
	s.wg.Wait()
}

func (s *Server) createPayout(w http.ResponseWriter, r *http.Request) {
	faults, ok := s.faults(w, r)
	if !ok {
		return
	}
	key := r.Header.Get("Idempotency-Key")
	var req payoutRequest
	if key == "" || !decode(r, &req) || req.Reference == "" || req.AccountNumber == "" || req.Amount <= 0 {
		http.Error(w, "Idempotency-Key, reference, account_number and a positive amount are required", http.StatusBadRequest)
		return
	}
	t, created := s.bank.Payout(key, req.Reference, req.AccountNumber, req.Amount, req.Currency, faults)
	if created {
		s.later(s.cfg.SettleAfter+faults.LateCallback, func(ctx context.Context) {
			settled, err := s.bank.Settle(t.ID, Faults{})
			if err == nil && !faults.NoCallback {
				s.callback(ctx, "payout."+settled.Status, settled, faults.DuplicateCallback)
			}
		})
	}
	if faults.ErrorAfter != 0 {
		http.Error(w, "the payout was recorded, but this reply was lost", faults.ErrorAfter)
		return
	}
	writeJSON(w, http.StatusAccepted, t)
}

func (s *Server) payoutByReference(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.faults(w, r); !ok {
		return
	}
	s.answer(w, func() (Transaction, error) { return s.bank.ByReference(r.URL.Query().Get("reference")) })
}

func (s *Server) transaction(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.faults(w, r); !ok {
		return
	}
	s.answer(w, func() (Transaction, error) { return s.bank.ByID(r.PathValue("id")) })
}

// createDeposit is money arriving from another bank; tests call it to start a deposit.
func (s *Server) createDeposit(w http.ResponseWriter, r *http.Request) {
	faults, ok := s.faults(w, r)
	if !ok {
		return
	}
	var req payoutRequest
	if !decode(r, &req) || req.Reference == "" || req.Amount <= 0 {
		http.Error(w, "reference and a positive amount are required", http.StatusBadRequest)
		return
	}
	t := s.bank.Deposit(req.Reference, req.Amount, req.Currency, faults)
	if !faults.NoCallback {
		s.later(faults.LateCallback, func(ctx context.Context) { s.callback(ctx, "deposit.received", t, faults.DuplicateCallback) })
	}
	writeJSON(w, http.StatusCreated, t)
}

// settlement is the daily file: one row per payout and deposit the bank settled that business day.
func (s *Server) settlement(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.faults(w, r); !ok {
		return
	}
	w.Header().Set("Content-Type", "text/csv")
	out := csv.NewWriter(w)
	_ = out.Write([]string{"settled_on", "bank_id", "type", "reference", "amount", "currency"})
	for _, t := range s.bank.Settled(r.PathValue("date")) {
		_ = out.Write([]string{t.SettledOn, t.ID, t.Type, t.Reference, strconv.FormatInt(t.Amount, 10), t.Currency})
	}
	out.Flush()
}

// totals exists only in the simulator: a real bank answers with statements, which reconciliation reads.
func (s *Server) totals(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.bank.Totals())
}

// faults applies the delay and the error that come before any work.
func (s *Server) faults(w http.ResponseWriter, r *http.Request) (Faults, bool) {
	faults, err := ParseFaults(r.Header.Get(FaultHeader))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return Faults{}, false
	}
	if faults.Delay > 0 {
		select {
		case <-time.After(faults.Delay):
		case <-r.Context().Done():
			return Faults{}, false
		}
	}
	if faults.ErrorBefore != 0 {
		http.Error(w, "simulated failure", faults.ErrorBefore)
		return Faults{}, false
	}
	return faults, true
}

func (s *Server) answer(w http.ResponseWriter, find func() (Transaction, error)) {
	t, err := find()
	if errors.Is(err, ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

// later runs work after d on a goroutine that Close cancels and waits for.
func (s *Server) later(d time.Duration, work func(context.Context)) {
	s.wg.Go(func() {
		select {
		case <-time.After(d):
			work(s.ctx)
		case <-s.ctx.Done():
		}
	})
}

func (s *Server) callback(ctx context.Context, eventType string, t Transaction, twice bool) {
	body, _ := json.Marshal(Event{Type: eventType, Transaction: t})
	sends := 1
	if twice {
		sends = 2
	}
	for range sends {
		s.deliver(ctx, body)
	}
}

// deliver retries a callback until the wallet answers 2xx, as banks and payment providers do, for about 15 s.
func (s *Server) deliver(ctx context.Context, body []byte) {
	wait := callbackFirstRetry
	for attempt := 1; ; attempt++ {
		if s.post(ctx, body) || attempt == callbackAttempts {
			return
		}
		select {
		case <-time.After(wait):
			wait *= 2
		case <-ctx.Done():
			return
		}
	}
}

// post signs at send time, so a retry carries a fresh timestamp.
func (s *Server) post(ctx context.Context, body []byte) bool {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.CallbackURL, bytes.NewReader(body))
	if err != nil {
		return false
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(bank.SignatureHeader, bank.Sign(s.cfg.Secret, s.clock.Now(), body))
	response, err := s.client.Do(request)
	if err != nil {
		s.logger.WarnContext(ctx, "callback failed", slog.String(logkey.Error, err.Error()))
		return false
	}
	_ = response.Body.Close()
	return response.StatusCode >= http.StatusOK && response.StatusCode < http.StatusMultipleChoices
}

func decode(r *http.Request, v any) bool {
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxBody)).Decode(v) == nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
