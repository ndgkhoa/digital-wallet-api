package httpapi

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/httpserver"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
)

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
