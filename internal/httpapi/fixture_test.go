package httpapi

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/httpserver"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ratelimit"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

const (
	testPolicy   = "2026-01"
	testPassword = "correct horse battery"
)

type api struct {
	router *gin.Engine
	tokens *identity.AccessTokens
	ledger *ledger.Service
	db     *postgres.DB
	logs   *syncBuffer
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func newAPI(t *testing.T) api {
	t.Helper()
	return newAPIWithRedis(t, testkit.Redis(t))
}

func newAPIWithRedis(t *testing.T, rdb *goredis.Client) api {
	t.Helper()
	db := testkit.Postgres(t).Connect(t)
	clk := testkit.NewClock(time.Date(2026, 12, 19, 8, 0, 0, 0, time.UTC))
	registry := prometheus.NewRegistry()
	logs := &syncBuffer{}
	logger := telemetry.NewLogger(logs, telemetry.LoggerConfig{Level: slog.LevelDebug, Service: "test", Version: "test", Env: "test"})

	tokens := newTokensForTest(t, clk)
	ledgerService, err := ledger.NewService(ledger.Deps{DB: db})
	require.NoError(t, err)
	hasher, err := identity.NewPasswordHasher(identity.Argon2Params{MemoryKiB: 64, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32}, 4)
	require.NoError(t, err)
	service, err := identity.NewService(t.Context(),
		identity.Config{PrivacyPolicyVersion: testPolicy, SessionTTL: 24 * time.Hour},
		identity.Deps{DB: db, Ledger: ledgerService, Hasher: hasher, PINHasher: testPINHasher(t), AccessTokens: tokens, Clock: clk},
	)
	require.NoError(t, err)
	transfers := newTransfersForTest(t, db, ledgerService, service, clk)
	limiter, err := ratelimit.New(rdb, registry, ids.New().String()+":")
	require.NoError(t, err)

	router, err := NewRouter(
		RouterConfig{RequestTimeout: 5 * time.Second, BodyLimit: 64 << 10},
		RouterDeps{
			Logger: logger, Metrics: httpserver.NewMetrics(registry),
			Identity: service, Ledger: ledgerService, Transfers: transfers, AccessTokens: tokens, Limiter: limiter,
		},
	)
	require.NoError(t, err)
	return api{router: router, tokens: tokens, ledger: ledgerService, db: db, logs: logs}
}

func newTokensForTest(t *testing.T, clk *testkit.Clock) *identity.AccessTokens {
	t.Helper()
	_, key, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	tokens, err := identity.NewAccessTokens(identity.TokenConfig{
		Issuer: "wallet", Audience: "wallet", TTL: 15 * time.Minute, Keys: map[string]ed25519.PrivateKey{"k1": key}, ActiveKeyID: "k1",
	}, clk)
	require.NoError(t, err)
	return tokens
}

func testContext(t *testing.T, method, target, authorization string) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	response := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(response)
	c.Request = httptest.NewRequestWithContext(t.Context(), method, target, nil)
	c.Request.Header.Set("Authorization", authorization)
	return c, response
}

type call struct {
	method   string
	path     string
	body     any
	token    string
	clientIP string
	headers  map[string]string
}

func (a api) do(t *testing.T, c call) *httptest.ResponseRecorder {
	t.Helper()
	var body io.Reader
	if c.body != nil {
		raw, err := json.Marshal(c.body)
		require.NoError(t, err)
		body = bytes.NewReader(raw)
	}
	request := httptest.NewRequestWithContext(t.Context(), c.method, c.path, body)
	if c.body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		request.Header.Set("Authorization", "Bearer "+c.token)
	}
	for name, value := range c.headers {
		request.Header.Set(name, value)
	}
	request.RemoteAddr = "192.0.2.10:4000"
	if c.clientIP != "" {
		request.RemoteAddr = c.clientIP + ":4000"
	}
	response := httptest.NewRecorder()
	a.router.ServeHTTP(response, request)
	return response
}

func decode[T any](t *testing.T, response *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &v), response.Body.String())
	return v
}

func (a api) register(t *testing.T, phone string) {
	t.Helper()
	response := a.do(t, call{method: http.MethodPost, path: "/v1/users", body: map[string]string{
		"phone_number": phone, "full_name": "Trần Thị Bình", "password": testPassword, "privacy_policy_version": testPolicy,
	}})
	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
}

func (a api) login(t *testing.T, phone string) map[string]any {
	t.Helper()
	response := a.do(t, call{method: http.MethodPost, path: "/v1/sessions", body: map[string]string{"phone_number": phone, "password": testPassword}})
	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
	return decode[map[string]any](t, response)
}

func requireProblem(t *testing.T, response *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	require.Equal(t, status, response.Code, response.Body.String())
	require.True(t, strings.HasPrefix(response.Header().Get("Content-Type"), httpserver.ProblemContentType))
	require.Equal(t, code, decode[httpserver.Problem](t, response).Code)
}

func testPINHasher(t *testing.T) *identity.PINHasher {
	t.Helper()
	hasher, err := identity.NewPINHasher(map[string][]byte{"p1": bytes.Repeat([]byte{1}, 32)}, "p1")
	require.NoError(t, err)
	return hasher
}
