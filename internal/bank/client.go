package bank

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/cenkalti/backoff/v5"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/sony/gobreaker/v2"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/ndgkhoa/digital-wallet-api/internal/funding"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry/logkey"
	"github.com/ndgkhoa/digital-wallet-api/internal/reconcile"
)

const (
	breakerConsecutive = 5
	breakerMinRequests = 20
	breakerFailRatio   = 0.5
	maxResponseBody    = 64 << 10
	// maxSettlementFile fits a day of 500,000 rows with room to spare.
	maxSettlementFile = 64 << 20
)

// The client speaks funding's port, so its errors are funding's.
var (
	ErrUnavailable = funding.ErrBankUnavailable
	ErrRejected    = funding.ErrBankRejected
	ErrNotFound    = funding.ErrBankNotFound
)

// Config holds the limits from docs/timeouts-and-failure-modes.md.
type Config struct {
	BaseURL        string
	ConnectTimeout time.Duration
	AttemptTimeout time.Duration
	MaxAttempts    uint
	BackoffMin     time.Duration
	BackoffMax     time.Duration
	BreakerWindow  time.Duration
	BreakerCooloff time.Duration
}

// payoutRequest is the body of a payout; the idempotency key travels as a header.
type payoutRequest struct {
	Reference     string `json:"reference"`
	AccountNumber string `json:"account_number"`
	Amount        int64  `json:"amount"`
	Currency      string `json:"currency"`
}

// transaction is a payout or deposit in the bank's wire format.
type transaction struct {
	ID            string `json:"id"`
	Type          string `json:"type"`
	Reference     string `json:"reference"`
	Amount        int64  `json:"amount"`
	Currency      string `json:"currency"`
	Status        string `json:"status"`
	FailureReason string `json:"failure_reason"`
}

// Client calls the bank with timeouts, one shared breaker, and retries only for payouts.
type Client struct {
	cfg     Config
	http    *http.Client
	breaker *gobreaker.CircuitBreaker[[]byte]
	calls   *prometheus.CounterVec
	state   prometheus.Gauge
	logger  *slog.Logger
	tracer  trace.Tracer
}

type definite struct{ err error }

func (d definite) Error() string { return d.err.Error() }
func (d definite) Unwrap() error { return d.err }

// Defaults are the limits in docs/timeouts-and-failure-modes.md.
func Defaults(baseURL string) Config {
	return Config{
		BaseURL: baseURL, ConnectTimeout: 3 * time.Second, AttemptTimeout: 10 * time.Second, MaxAttempts: 3,
		BackoffMin: 200 * time.Millisecond, BackoffMax: 2 * time.Second, BreakerWindow: 30 * time.Second, BreakerCooloff: 30 * time.Second,
	}
}

func NewClient(cfg Config, registry prometheus.Registerer, logger *slog.Logger) (*Client, error) {
	if _, err := url.ParseRequestURI(cfg.BaseURL); err != nil || cfg.MaxAttempts == 0 || cfg.AttemptTimeout <= 0 {
		return nil, errors.New("bank client needs a base URL, attempts and an attempt timeout")
	}
	calls := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "wallet_bank_calls_total",
		Help: "Calls to the bank, by operation and result.",
	}, []string{"operation", "result"})
	state := prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "wallet_bank_breaker_state",
		Help: "State of the bank circuit breaker: 0 closed, 1 half-open, 2 open.",
	})
	for _, collector := range []prometheus.Collector{calls, state} {
		if err := registry.Register(collector); err != nil {
			return nil, fmt.Errorf("register bank metrics: %w", err)
		}
	}
	c := &Client{
		cfg: cfg,
		// otelhttp sends traceparent, so the bank's side of a call joins our trace.
		http:   &http.Client{Transport: otelhttp.NewTransport(newTransport(cfg.ConnectTimeout))},
		tracer: otel.Tracer("github.com/ndgkhoa/digital-wallet-api/internal/bank"),
		calls:  calls,
		state:  state,
		logger: logger,
	}
	c.breaker = gobreaker.NewCircuitBreaker[[]byte](gobreaker.Settings{
		Name:     "bank",
		Interval: cfg.BreakerWindow,
		Timeout:  cfg.BreakerCooloff,
		ReadyToTrip: func(counts gobreaker.Counts) bool {
			return counts.ConsecutiveFailures >= breakerConsecutive ||
				(counts.Requests >= breakerMinRequests && float64(counts.TotalFailures)/float64(counts.Requests) >= breakerFailRatio)
		},
		// A refusal or a missing transaction is an answer, not a sign the bank is down.
		IsSuccessful:  func(err error) bool { return err == nil || errors.As(err, new(definite)) },
		OnStateChange: func(_ string, _, to gobreaker.State) { state.Set(float64(to)) },
	})
	return c, nil
}

// newTransport starts from Go's default transport, keeping its idle, TLS and HTTP/2 settings, and only
// bounds how long a connection may take to open.
func newTransport(connectTimeout time.Duration) *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = (&net.Dialer{Timeout: connectTimeout, KeepAlive: 30 * time.Second}).DialContext
	return t
}

// Payout retries with backoff because the idempotency key makes a repeat harmless; 4xx is never retried.
func (c *Client) Payout(ctx context.Context, order funding.PayoutOrder) (funding.BankTransaction, error) {
	body, err := json.Marshal(payoutRequest{
		Reference: order.Reference, AccountNumber: order.AccountNumber, Amount: order.Amount, Currency: order.Currency,
	})
	if err != nil {
		return funding.BankTransaction{}, err
	}
	retry := backoff.NewExponentialBackOff()
	retry.InitialInterval, retry.MaxInterval = c.cfg.BackoffMin, c.cfg.BackoffMax
	attempt := 0
	raw, err := backoff.Retry(ctx, func() ([]byte, error) {
		attempt++
		if attempt > 1 {
			c.calls.WithLabelValues("payout", "retry").Inc()
			c.logger.WarnContext(ctx, "bank call retried", slog.Int(logkey.Attempt, attempt))
		}
		raw, err := c.call(ctx, apiCall{
			operation: "payout", method: http.MethodPost, path: "/v1/payouts", key: order.IdempotencyKey, body: body, limit: maxResponseBody,
		})
		if errors.As(err, new(definite)) {
			return nil, backoff.Permanent(err)
		}
		return raw, err
	}, backoff.WithBackOff(retry), backoff.WithMaxTries(c.cfg.MaxAttempts))
	if err != nil {
		return funding.BankTransaction{}, err
	}
	return decode(raw)
}

// PayoutByReference finds a payout by our reference, for when the first reply never came.
func (c *Client) PayoutByReference(ctx context.Context, reference string) (funding.BankTransaction, error) {
	return c.lookup(ctx, "payout_status", "/v1/payouts?reference="+url.QueryEscape(reference))
}

// Transaction confirms a callback by asking the bank directly.
func (c *Client) Transaction(ctx context.Context, id string) (funding.BankTransaction, error) {
	return c.lookup(ctx, "transaction_status", "/v1/transactions/"+url.PathEscape(id))
}

// SettlementFile downloads the bank's file for a business date, given as YYYY-MM-DD.
func (c *Client) SettlementFile(ctx context.Context, date string) ([]byte, error) {
	raw, err := c.call(ctx, apiCall{
		operation: "settlement_file", method: http.MethodGet, path: "/v1/settlements/" + url.PathEscape(date), limit: maxSettlementFile,
	})
	if errors.Is(err, ErrNotFound) {
		return nil, fmt.Errorf("%w: %w", reconcile.ErrFileNotFound, err)
	}
	return raw, err
}

// lookup tries once: the job that asks retries on its own schedule, so there is no retry inside a retry.
func (c *Client) lookup(ctx context.Context, operation, path string) (funding.BankTransaction, error) {
	raw, err := c.call(ctx, apiCall{operation: operation, method: http.MethodGet, path: path, limit: maxResponseBody})
	if err != nil {
		return funding.BankTransaction{}, err
	}
	return decode(raw)
}

// apiCall is one call to the bank: key is the idempotency key, empty for lookups; limit caps the reply.
type apiCall struct {
	operation, method, path, key string
	body                         []byte
	limit                        int64
}

// call is one attempt through the breaker, classified as success, definite refusal or unknown outcome.
func (c *Client) call(ctx context.Context, r apiCall) (raw []byte, err error) {
	ctx, span := c.tracer.Start(ctx, "bank."+r.operation, trace.WithSpanKind(trace.SpanKindClient))
	defer func() {
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, result(err))
		}
		span.End()
	}()
	before := c.breaker.State()
	raw, err = c.breaker.Execute(func() ([]byte, error) {
		attemptCtx, cancel := context.WithTimeout(ctx, c.cfg.AttemptTimeout)
		defer cancel()
		request, err := http.NewRequestWithContext(attemptCtx, r.method, c.cfg.BaseURL+r.path, bytes.NewReader(r.body))
		if err != nil {
			return nil, definite{err}
		}
		request.Header.Set("Content-Type", "application/json")
		if r.key != "" {
			request.Header.Set("Idempotency-Key", r.key)
		}
		response, err := c.http.Do(request)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		defer func() { _ = response.Body.Close() }()
		raw, err := io.ReadAll(io.LimitReader(response.Body, r.limit+1))
		switch {
		case err != nil || response.StatusCode >= http.StatusInternalServerError:
			return nil, fmt.Errorf("%w: status %d", ErrUnavailable, response.StatusCode)
		case response.StatusCode == http.StatusNotFound:
			return nil, definite{ErrNotFound}
		case response.StatusCode >= http.StatusBadRequest:
			return nil, definite{fmt.Errorf("%w: status %d", ErrRejected, response.StatusCode)}
		case int64(len(raw)) > r.limit:
			// A cut reply may hide a payout that went through, so it is no answer.
			return nil, fmt.Errorf("%w: reply longer than %d bytes", ErrUnavailable, r.limit)
		}
		return raw, nil
	})
	if errors.Is(err, gobreaker.ErrOpenState) || errors.Is(err, gobreaker.ErrTooManyRequests) {
		err = fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if after := c.breaker.State(); after != before {
		c.logger.WarnContext(ctx, "circuit breaker changed state",
			slog.String(logkey.Breaker, "bank"), slog.String(logkey.From, before.String()), slog.String(logkey.To, after.String()))
	}
	c.calls.WithLabelValues(r.operation, result(err)).Inc()
	return raw, err
}

func result(err error) string {
	switch {
	case err == nil:
		return "success"
	case errors.Is(err, ErrNotFound):
		return "not_found"
	case errors.Is(err, ErrRejected):
		return "rejected"
	}
	return "unavailable"
}

func decode(raw []byte) (funding.BankTransaction, error) {
	var t transaction
	if err := json.Unmarshal(raw, &t); err != nil {
		return funding.BankTransaction{}, fmt.Errorf("%w: unreadable reply: %w", ErrUnavailable, err)
	}
	return funding.BankTransaction{
		ID: t.ID, Type: t.Type, Reference: t.Reference, Amount: t.Amount,
		Currency: t.Currency, Status: t.Status, FailureReason: t.FailureReason,
	}, nil
}
