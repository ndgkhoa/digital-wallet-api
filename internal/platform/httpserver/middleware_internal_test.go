package httpserver

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry/logkey"
)

func TestRequestID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		incoming string
		keep     bool
	}{
		{name: "well-formed id is kept", incoming: "client-123", keep: true},
		{name: "missing id is created"},
		{name: "id with other characters is replaced", incoming: "abc<script>"},
		{name: "id longer than 64 characters is replaced", incoming: strings.Repeat("a", 65)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var seen string
			router := newRouter(RequestID())
			router.GET("/", func(c *gin.Context) { seen = telemetry.RequestID(c.Request.Context()) })
			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
			if tt.incoming != "" {
				request.Header.Set(RequestIDHeader, tt.incoming)
			}

			response := serve(router, request)

			got := response.Header().Get(RequestIDHeader)
			require.Equal(t, got, seen)
			if tt.keep {
				require.Equal(t, tt.incoming, got)
			} else {
				require.Regexp(t, `^[0-9a-f-]{36}$`, got)
			}
		})
	}
}

func TestBodyLimit(t *testing.T) {
	t.Parallel()

	t.Run("declared oversized body is rejected before the handler", func(t *testing.T) {
		t.Parallel()
		called := false
		router := newRouter(RequestID(), BodyLimit(8))
		router.POST("/", func(*gin.Context) { called = true })

		response := serve(router, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("123456789")))

		require.False(t, called)
		requireProblem(t, response, CodePayloadTooLarge)
	})

	t.Run("undeclared oversized body stops at the limit", func(t *testing.T) {
		t.Parallel()
		var readErr error
		router := newRouter(BodyLimit(8))
		router.POST("/", func(c *gin.Context) { _, readErr = io.ReadAll(c.Request.Body) })
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", io.NopCloser(strings.NewReader("123456789")))
		request.ContentLength = -1

		serve(router, request)

		var maxBytesErr *http.MaxBytesError
		require.ErrorAs(t, readErr, &maxBytesErr)
	})
}

func TestDeadline(t *testing.T) {
	t.Parallel()
	var deadline time.Time
	var ok bool
	router := newRouter(Deadline(time.Second))
	router.GET("/", func(c *gin.Context) { deadline, ok = c.Request.Context().Deadline() })

	serve(router, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))

	require.True(t, ok)
	require.WithinDuration(t, time.Now().Add(time.Second), deadline, 100*time.Millisecond)
}

func TestRecoverAndRequestLog(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	logger := telemetry.NewLogger(&logs, telemetry.LoggerConfig{Level: slog.LevelInfo})
	registry := prometheus.NewRegistry()
	metrics, err := NewMetrics(registry)
	require.NoError(t, err)
	router := newRouter(RequestID(), RequestLog(logger, metrics), Recover(logger))
	router.GET("/v1/boom/:id", func(*gin.Context) { panic("broken invariant") })

	response := serve(router, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/boom/42", nil))

	problem := requireProblem(t, response, CodeInternalError)
	require.Empty(t, problem.Detail)
	require.NotContains(t, response.Body.String(), "broken invariant")

	lines := decodeLines(t, &logs)
	require.Len(t, lines, 2)
	require.Equal(t, "panic recovered", lines[0][slog.MessageKey])
	require.Equal(t, "http request", lines[1][slog.MessageKey])
	require.Equal(t, "ERROR", lines[1][slog.LevelKey])
	require.Equal(t, "/v1/boom/:id", lines[1][logkey.HTTPRoute])
	require.InDelta(t, http.StatusInternalServerError, lines[1][logkey.HTTPStatus], 0)
	require.Equal(t, CodeInternalError.Code, lines[1][logkey.ErrorType])
	require.Equal(t, problem.RequestID, lines[1][logkey.RequestID])
	require.InDelta(t, 1, testutil.ToFloat64(metrics.requests.WithLabelValues("GET", "/v1/boom/:id", "500")), 0)
}

func TestRequestLog_ClientErrorIsInfo(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	logger := telemetry.NewLogger(&logs, telemetry.LoggerConfig{Level: slog.LevelInfo})
	metrics, err := NewMetrics(prometheus.NewRegistry())
	require.NoError(t, err)
	router := newRouter(RequestLog(logger, metrics))
	router.NoRoute(func(c *gin.Context) { AbortWithProblem(c, CodeNotFound, "") })

	serve(router, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/nowhere", nil))

	line := decodeLines(t, &logs)[0]
	require.Equal(t, "INFO", line[slog.LevelKey])
	require.Equal(t, unmatchedRoute, line[logkey.HTTPRoute])
}

func TestRecover_LetsAbortHandlerThrough(t *testing.T) {
	t.Parallel()
	router := newRouter(Recover(slog.New(slog.DiscardHandler)))
	router.GET("/", func(*gin.Context) { panic(http.ErrAbortHandler) })

	require.PanicsWithValue(t, http.ErrAbortHandler, func() {
		serve(router, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
	})
}

func TestRequestLog_UnknownMethodIsOther(t *testing.T) {
	t.Parallel()
	metrics, err := NewMetrics(prometheus.NewRegistry())
	require.NoError(t, err)
	router := newRouter(RequestLog(slog.New(slog.DiscardHandler), metrics))

	serve(router, httptest.NewRequestWithContext(t.Context(), "BREW", "/", nil))

	require.InDelta(t, 1, testutil.ToFloat64(metrics.requests.WithLabelValues("_OTHER", unmatchedRoute, "404")), 0)
}

func newRouter(middleware ...gin.HandlerFunc) *gin.Engine {
	router := gin.New()
	router.Use(middleware...)
	return router
}

func serve(handler http.Handler, request *http.Request) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func requireProblem(tb testing.TB, response *httptest.ResponseRecorder, want ErrorCode) Problem {
	tb.Helper()
	require.Equal(tb, want.Status, response.Code)
	require.Equal(tb, ProblemContentType, response.Header().Get("Content-Type"))
	var problem Problem
	require.NoError(tb, json.Unmarshal(response.Body.Bytes(), &problem))
	require.Equal(tb, want.Code, problem.Code)
	require.Equal(tb, want.Status, problem.Status)
	require.Equal(tb, problemTypeBase+want.Code, problem.Type)
	return problem
}

func decodeLines(tb testing.TB, logs *bytes.Buffer) []map[string]any {
	tb.Helper()
	var lines []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(logs.String()), "\n") {
		var decoded map[string]any
		require.NoError(tb, json.Unmarshal([]byte(line), &decoded))
		lines = append(lines, decoded)
	}
	return lines
}

func TestNewMetrics_RefusesARegistryThatHasThem(t *testing.T) {
	t.Parallel()
	registry := prometheus.NewRegistry()
	_, err := NewMetrics(registry)
	require.NoError(t, err)

	_, again := NewMetrics(registry)

	require.ErrorContains(t, again, "register HTTP metrics")
}
