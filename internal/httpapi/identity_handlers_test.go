package httpapi

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIdentity_SessionLifecycle(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	a.register(t, "0912345678")

	session := a.login(t, "+84912345678")
	require.Equal(t, "Bearer", session["token_type"])
	require.InDelta(t, 900, session["expires_in"], 0)
	access, refresh := session["access_token"].(string), session["refresh_token"].(string)

	me := a.do(t, call{method: http.MethodGet, path: "/v1/me", token: access})
	require.Equal(t, http.StatusOK, me.Code, me.Body.String())
	profile := decode[map[string]any](t, me)
	require.Equal(t, "+84912345678", profile["phone_number"])
	require.Equal(t, "customer", profile["role"])
	require.NotEmpty(t, profile["wallet_id"])
	require.Equal(t, "no-store", me.Header().Get("Cache-Control"))

	refreshed := a.do(t, call{method: http.MethodPost, path: "/v1/sessions/refresh", body: map[string]string{"refresh_token": refresh}})
	require.Equal(t, http.StatusOK, refreshed.Code, refreshed.Body.String())
	next := decode[map[string]any](t, refreshed)

	reused := a.do(t, call{method: http.MethodPost, path: "/v1/sessions/refresh", body: map[string]string{"refresh_token": refresh}})
	requireProblem(t, reused, http.StatusUnauthorized, "unauthenticated")
	revoked := a.do(t, call{method: http.MethodPost, path: "/v1/sessions/refresh", body: map[string]string{"refresh_token": next["refresh_token"].(string)}})
	requireProblem(t, revoked, http.StatusUnauthorized, "unauthenticated")

	other := a.login(t, "0912345678")
	logout := a.do(t, call{method: http.MethodDelete, path: "/v1/sessions/current", token: other["access_token"].(string)})
	require.Equal(t, http.StatusNoContent, logout.Code, logout.Body.String())
	afterLogout := a.do(t, call{method: http.MethodPost, path: "/v1/sessions/refresh", body: map[string]string{"refresh_token": other["refresh_token"].(string)}})
	requireProblem(t, afterLogout, http.StatusUnauthorized, "unauthenticated")

	logs := a.logs.String()
	for _, secret := range []string{testPassword, access, refresh, next["access_token"].(string), next["refresh_token"].(string), "0912345678", "+84912345678"} {
		require.NotContains(t, logs, secret)
	}
}

func TestIdentity_Errors(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	a.register(t, "0912345678")

	tests := []struct {
		name   string
		call   call
		status int
		code   string
	}{
		{
			name: "registering a taken phone number",
			call: call{method: http.MethodPost, path: "/v1/users", body: map[string]string{
				"phone_number": "+84912345678", "full_name": "X", "password": testPassword, "privacy_policy_version": testPolicy,
			}},
			status: http.StatusConflict, code: "phone_number_taken",
		},
		{
			name: "registering under an old privacy policy",
			call: call{method: http.MethodPost, path: "/v1/users", body: map[string]string{
				"phone_number": "0987654321", "full_name": "X", "password": testPassword, "privacy_policy_version": "2025-01",
			}},
			status: http.StatusUnprocessableEntity, code: "privacy_policy_outdated",
		},
		{
			name: "registering with a role",
			call: call{method: http.MethodPost, path: "/v1/users", body: map[string]string{
				"phone_number": "0987654321", "full_name": "X", "password": testPassword, "privacy_policy_version": testPolicy, "role": "admin",
			}},
			status: http.StatusBadRequest, code: "validation_failed",
		},
		{
			name:   "logging in with a wrong password",
			call:   call{method: http.MethodPost, path: "/v1/sessions", body: map[string]string{"phone_number": "0912345678", "password": "wrong password"}},
			status: http.StatusUnauthorized, code: "invalid_credentials",
		},
		{
			name:   "logging in with an unknown phone number",
			call:   call{method: http.MethodPost, path: "/v1/sessions", body: map[string]string{"phone_number": "0987654321", "password": testPassword}},
			status: http.StatusUnauthorized, code: "invalid_credentials",
		},
		{
			name:   "refreshing with a made-up token",
			call:   call{method: http.MethodPost, path: "/v1/sessions/refresh", body: map[string]string{"refresh_token": "made-up"}},
			status: http.StatusUnauthorized, code: "unauthenticated",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response := a.do(t, tt.call)
			requireProblem(t, response, tt.status, tt.code)
		})
	}
}
