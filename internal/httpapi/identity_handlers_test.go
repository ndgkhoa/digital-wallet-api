package httpapi_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/httpserver"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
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
	require.Equal(t, "nosniff", me.Header().Get("X-Content-Type-Options"))
	require.Equal(t, "frame-ancestors 'none'", me.Header().Get("Content-Security-Policy"))
	require.Equal(t, "DENY", me.Header().Get("X-Frame-Options"))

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

func TestPersonalData_ExportThenClose(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	a.register(t, "0912345678")
	token := a.login(t, "0912345678")["access_token"].(string)

	exported := a.do(t, call{method: http.MethodGet, path: "/v1/me/export", token: token})
	require.Equal(t, http.StatusOK, exported.Code, exported.Body.String())
	body := decode[map[string]any](t, exported)
	require.Equal(t, testPolicy, body["consent"].(map[string]any)["privacy_policy_version"])
	require.Len(t, body["sessions"], 1)

	second := a.login(t, "0912345678")["access_token"].(string)
	require.Equal(t, http.StatusNoContent, a.do(t, call{method: http.MethodDelete, path: "/v1/sessions/current", token: second}).Code)
	sessions := decode[map[string]any](t, a.do(t, call{method: http.MethodGet, path: "/v1/me/export", token: token}))["sessions"].([]any)
	require.Len(t, sessions, 2)
	require.Equal(t, "logout", sessions[0].(map[string]any)["revoke_reason"])

	wrong := a.do(t, call{method: http.MethodPost, path: "/v1/me/closure", token: token, body: map[string]string{"password": "wrong password"}})
	requireProblem(t, wrong, http.StatusUnprocessableEntity, "password_incorrect")
	closed := a.do(t, call{method: http.MethodPost, path: "/v1/me/closure", token: token, body: map[string]string{"password": testPassword}})
	require.Equal(t, http.StatusNoContent, closed.Code, closed.Body.String())

	login := a.do(t, call{method: http.MethodPost, path: "/v1/sessions", body: map[string]string{"phone_number": "0912345678", "password": testPassword}})
	requireProblem(t, login, http.StatusUnauthorized, "invalid_credentials")
	again := a.do(t, call{method: http.MethodPost, path: "/v1/me/closure", token: token, body: map[string]string{"password": testPassword}})
	requireProblem(t, again, http.StatusUnauthorized, "unauthenticated")
}

func TestSetTransactionPin(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	a.register(t, "0912345678")
	token := a.login(t, "0912345678")["access_token"].(string)
	setPIN := func(password, pin string) call {
		return call{method: http.MethodPut, path: "/v1/me/pin", token: token, body: map[string]string{"password": password, "pin": pin}}
	}

	response := a.do(t, setPIN(testPassword, "482917"))
	require.Equal(t, http.StatusNoContent, response.Code, response.Body.String())

	requireProblem(t, a.do(t, setPIN("wrong password", "482917")), http.StatusUnprocessableEntity, "password_incorrect")
	simple := a.do(t, setPIN(testPassword, "123456"))
	requireProblem(t, simple, http.StatusBadRequest, "validation_failed")
	require.Equal(t, []httpserver.FieldError{{Field: "pin", Code: "too_simple"}}, decode[httpserver.Problem](t, simple).Errors)

	for range 2 {
		a.do(t, setPIN("wrong password", "482917"))
	}
	requireProblem(t, a.do(t, setPIN(testPassword, "482917")), http.StatusTooManyRequests, "rate_limited")
	require.NotContains(t, a.logs.String(), "482917")
}

func TestSetTransactionPin_IsForCustomersOnly(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	staff, err := a.tokens.Issue(identity.Actor{UserID: ids.New(), SessionID: ids.New(), Role: identity.RoleSupport})
	require.NoError(t, err)

	response := a.do(t, call{method: http.MethodPut, path: "/v1/me/pin", token: staff.Value, body: map[string]string{"password": testPassword, "pin": "482917"}})

	requireProblem(t, response, http.StatusForbidden, "forbidden")
}

func TestWallets_OperatorFreezesAndLifts(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	alice := a.customer(t, "0912345678", 100_000)
	a.customer(t, "0987654321", 0)
	operator := a.staff(t, identity.RoleOperator, "+84900000101").token
	change := func(token, action, walletID, reason string) call {
		return call{method: http.MethodPost, path: "/v1/admin/wallets/" + walletID + "/" + action, token: token, body: map[string]string{"reason": reason}}
	}

	requireProblem(t, a.do(t, change(alice.token, "freeze", alice.walletID, "mine")), http.StatusForbidden, "forbidden")
	frozen := a.do(t, change(operator, "freeze", alice.walletID, "Customer reported a stolen phone"))
	require.Equal(t, http.StatusOK, frozen.Code, frozen.Body.String())
	require.Equal(t, "frozen", decode[map[string]any](t, frozen)["status"])
	requireProblem(t, a.do(t, change(operator, "freeze", alice.walletID, "again")), http.StatusConflict, "invalid_state")
	requireProblem(t, a.do(t, transferCall(alice, "0987654321", "1000", ids.New().String())), http.StatusUnprocessableEntity, "wallet_frozen")
	requireProblem(t, a.do(t, change(operator, "freeze", ids.New().String(), "fraud")), http.StatusNotFound, "not_found")
	requireProblem(t, a.do(t, change(operator, "unfreeze", alice.walletID, "")), http.StatusBadRequest, "validation_failed")
	requireProblem(t, a.do(t, change(operator, "unfreeze", a.customer(t, "0977777777", 0).walletID, "not frozen")), http.StatusConflict, "invalid_state")

	lifted := a.do(t, change(operator, "unfreeze", alice.walletID, "Phone recovered"))
	require.Equal(t, http.StatusOK, lifted.Code, lifted.Body.String())
	require.Equal(t, "active", decode[map[string]any](t, lifted)["status"])
	require.Equal(t, http.StatusCreated, a.do(t, transferCall(alice, "0987654321", "1000", ids.New().String())).Code)
}

func TestWallets_FreezeNamesABlankReasonAsTooShort(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	alice := a.customer(t, "0912345678", 0)
	operator := a.staff(t, identity.RoleOperator, "+84900000101").token

	blank := a.do(t, call{method: http.MethodPost, path: "/v1/admin/wallets/" + alice.walletID + "/freeze", token: operator, body: map[string]string{"reason": "   "}})

	requireProblem(t, blank, http.StatusBadRequest, "validation_failed")
	require.Equal(t, []httpserver.FieldError{{Field: "reason", Code: "min_length"}}, decode[httpserver.Problem](t, blank).Errors,
		"the same code the schema gives an empty reason")
}
