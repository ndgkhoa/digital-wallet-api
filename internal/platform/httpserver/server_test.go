package httpserver

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	goleak.VerifyTestMain(m)
}

func TestServe_FinishesRequestInFlightOnShutdown(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		time.Sleep(200 * time.Millisecond)
		_, _ = io.WriteString(w, "done")
	})
	listener, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan error, 1)
	go func() { served <- Serve(ctx, New(Config{}, handler), listener, 5*time.Second) }()

	type result struct {
		body string
		err  error
	}
	responded := make(chan result, 1)
	go func() {
		request, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+listener.Addr().String(), nil)
		if err != nil {
			responded <- result{err: err}
			return
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			responded <- result{err: err}
			return
		}
		defer func() { _ = response.Body.Close() }()
		body, err := io.ReadAll(response.Body)
		responded <- result{body: string(body), err: err}
	}()
	<-started
	cancel()

	got := <-responded
	require.NoError(t, got.err)
	require.Equal(t, "done", got.body)
	require.NoError(t, <-served)
}

func TestServe_ReturnsListenerErrors(t *testing.T) {
	t.Parallel()
	listener, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	require.NoError(t, listener.Close())

	err = Serve(t.Context(), New(Config{}, http.NotFoundHandler()), listener, time.Second)

	require.ErrorIs(t, err, net.ErrClosed)
}

func TestAdminHandler_Readiness(t *testing.T) {
	t.Parallel()
	errDown := errors.New("connection refused")
	tests := []struct {
		name       string
		checks     []Check
		wantStatus int
		wantBody   string
	}{
		{
			name:       "ready when every check passes",
			checks:     []Check{{Name: "postgres", Run: func(context.Context) error { return nil }}},
			wantStatus: http.StatusOK,
			wantBody:   `{"status":"ok"}`,
		},
		{
			name: "unavailable lists the failed checks",
			checks: []Check{
				{Name: "postgres", Run: func(context.Context) error { return errDown }},
				{Name: "schema", Run: func(context.Context) error { return nil }},
			},
			wantStatus: http.StatusServiceUnavailable,
			wantBody:   `{"status":"unavailable","failed":["postgres"]}`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			handler := newAdmin(test.checks)

			response := serve(handler, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/readyz", nil))

			require.Equal(t, test.wantStatus, response.Code)
			require.JSONEq(t, test.wantBody, response.Body.String())
		})
	}
}

func TestAdminHandler_LogLevel(t *testing.T) {
	t.Parallel()
	level := new(slog.LevelVar)
	handler := NewAdminHandler(AdminDeps{Logger: slog.New(slog.DiscardHandler), Level: level, Registry: prometheus.NewRegistry()})

	response := serve(handler, httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/loglevel", strings.NewReader("debug")))
	require.Equal(t, http.StatusOK, response.Code)
	require.Equal(t, slog.LevelDebug, level.Level())

	response = serve(handler, httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/loglevel", strings.NewReader("loud")))
	require.Equal(t, http.StatusBadRequest, response.Code)
	require.Equal(t, slog.LevelDebug, level.Level())
}

func TestAdminHandler_LivenessAndMetrics(t *testing.T) {
	t.Parallel()
	handler := newAdmin(nil)

	require.Equal(t, http.StatusOK, serve(handler, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/livez", nil)).Code)
	metrics := serve(handler, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", nil))
	require.Equal(t, http.StatusOK, metrics.Code)
}

func newAdmin(checks []Check) http.Handler {
	return NewAdminHandler(AdminDeps{
		Logger:   slog.New(slog.DiscardHandler),
		Level:    new(slog.LevelVar),
		Registry: prometheus.NewRegistry(),
		Checks:   checks,
	})
}
