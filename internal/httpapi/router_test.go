package httpapi

import (
	"encoding/json"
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

func TestNewRouter_RequiresDependencies(t *testing.T) {
	_, err := NewRouter(RouterConfig{}, RouterDeps{})

	require.Error(t, err)
}
