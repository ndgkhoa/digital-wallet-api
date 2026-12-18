package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/httpserver"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(m.Run())
}

func TestNewRouter_UnknownRouteIsProblemWithRequestID(t *testing.T) {
	t.Parallel()
	router, err := NewRouter(
		RouterConfig{RequestTimeout: time.Second, BodyLimit: 1024},
		RouterDeps{Logger: slog.New(slog.DiscardHandler), Metrics: httpserver.NewMetrics(prometheus.NewRegistry())},
	)
	require.NoError(t, err)
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/nothing-here", nil)
	request.Header.Set(httpserver.RequestIDHeader, "trace-me-1")
	response := httptest.NewRecorder()

	router.ServeHTTP(response, request)

	require.Equal(t, http.StatusNotFound, response.Code)
	require.Equal(t, httpserver.ProblemContentType, response.Header().Get("Content-Type"))
	require.Equal(t, "trace-me-1", response.Header().Get(httpserver.RequestIDHeader))
	var problem httpserver.Problem
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &problem))
	require.Equal(t, "not_found", problem.Code)
	require.Equal(t, "trace-me-1", problem.RequestID)
}

func TestHandlerError(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		err  error
		want int
	}{
		{name: "deadline exceeded is retryable", err: fmt.Errorf("post entry: %w", context.DeadlineExceeded), want: http.StatusServiceUnavailable},
		{name: "any other error is internal", err: errors.New("broken invariant"), want: http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			response := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(response)
			c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/anything", nil)

			handlerError(c, tt.err)

			require.Equal(t, tt.want, response.Code)
		})
	}
}

func TestNewRouter_RequiresDependencies(t *testing.T) {
	t.Parallel()
	_, err := NewRouter(RouterConfig{}, RouterDeps{})

	require.ErrorContains(t, err, "router needs a logger and metrics")
}
