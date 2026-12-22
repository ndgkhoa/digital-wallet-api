package httpapi_test

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/bank"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

func TestRateLimits_LoginIsLimitedPerPhoneNumber(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	a.register(t, "0912345678")
	wrong := map[string]string{"phone_number": "0912345678", "password": "wrong password"}

	for i := range 5 {
		response := a.do(t, call{method: http.MethodPost, path: "/v1/sessions", body: wrong, clientIP: "198.51.100." + strconv.Itoa(i+1)})
		requireProblem(t, response, http.StatusUnauthorized, "invalid_credentials")
		require.Equal(t, strconv.Itoa(4-i), response.Header().Get("RateLimit-Remaining"))
	}
	blocked := a.do(t, call{method: http.MethodPost, path: "/v1/sessions", body: map[string]string{"phone_number": "+84912345678", "password": testPassword}, clientIP: "198.51.100.99"})
	requireProblem(t, blocked, http.StatusTooManyRequests, "rate_limited")
	retryAfter, err := strconv.Atoi(blocked.Header().Get("Retry-After"))
	require.NoError(t, err)
	require.Positive(t, retryAfter)
}

func TestRateLimits_EveryResponseCarriesTheHeaders(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	tests := []struct {
		name string
		call call
	}{
		{name: "unauthenticated", call: call{method: http.MethodGet, path: "/v1/me"}},
		{name: "unknown route", call: call{method: http.MethodGet, path: "/v1/nothing-here"}},
		{name: "invalid body", call: call{method: http.MethodPost, path: "/v1/users", body: map[string]string{}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			response := a.do(t, tt.call)

			require.NotEmpty(t, response.Header().Get("RateLimit-Limit"))
			require.NotEmpty(t, response.Header().Get("RateLimit-Remaining"))
			require.NotEmpty(t, response.Header().Get("RateLimit-Reset"))
		})
	}
}

func TestRateLimits_WhenRedisIsDown(t *testing.T) {
	t.Parallel()
	a := newAPIWithRedis(t, testkit.RedisAt(t, "redis://127.0.0.1:1"))

	register := a.do(t, call{method: http.MethodPost, path: "/v1/users", body: map[string]string{
		"phone_number": "0912345678", "full_name": "An", "password": testPassword, "privacy_policy_version": testPolicy,
	}})
	require.Equal(t, http.StatusCreated, register.Code, "other routes fail open")

	login := a.do(t, call{method: http.MethodPost, path: "/v1/sessions", body: map[string]string{"phone_number": "0912345678", "password": testPassword}})
	requireProblem(t, login, http.StatusServiceUnavailable, "service_unavailable")
	refresh := a.do(t, call{method: http.MethodPost, path: "/v1/sessions/refresh", body: map[string]string{"refresh_token": "x"}})
	requireProblem(t, refresh, http.StatusServiceUnavailable, "service_unavailable")
	require.Contains(t, a.logs.String(), "rate limit bypassed")
}

func TestRateLimits_BankCallbacksHaveTheirOwnBucket(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	const ip = "203.0.113.7"
	signed := a.bankCallback(t, depositCallback, bank.Sign([]byte(testBankSecret), a.clock.Now(), []byte(depositCallback)))
	signed.clientIP = ip

	callback := a.do(t, signed)
	customer := a.do(t, call{method: http.MethodGet, path: "/v1/me", clientIP: ip})
	untouched := a.do(t, call{method: http.MethodGet, path: "/v1/me", clientIP: "203.0.113.8"})

	require.Equal(t, http.StatusNoContent, callback.Code, callback.Body.String())
	require.Equal(t, "6000", callback.Header().Get("RateLimit-Limit"))
	require.Equal(t, "600", customer.Header().Get("RateLimit-Limit"))
	require.Equal(t, untouched.Header().Get("RateLimit-Remaining"), customer.Header().Get("RateLimit-Remaining"),
		"the callback did not spend the customer bucket")
}
