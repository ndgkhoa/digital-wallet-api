package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/httpapi"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/httpserver"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(m.Run())
}

func TestNewRouter_UnknownRouteIsProblemWithRequestID(t *testing.T) {
	t.Parallel()
	router := newAPI(t).router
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
	t.Parallel()
	_, err := httpapi.NewRouter(httpapi.RouterConfig{}, httpapi.RouterDeps{})

	require.ErrorContains(t, err, "router needs a logger, metrics")
}
