package httpapi

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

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

	wrong := a.do(t, call{method: http.MethodPost, path: "/v1/me/closure", token: token, body: map[string]string{"password": "wrong password"}})
	requireProblem(t, wrong, http.StatusUnprocessableEntity, "password_incorrect")
	closed := a.do(t, call{method: http.MethodPost, path: "/v1/me/closure", token: token, body: map[string]string{"password": testPassword}})
	require.Equal(t, http.StatusNoContent, closed.Code, closed.Body.String())

	login := a.do(t, call{method: http.MethodPost, path: "/v1/sessions", body: map[string]string{"phone_number": "0912345678", "password": testPassword}})
	requireProblem(t, login, http.StatusUnauthorized, "invalid_credentials")
	again := a.do(t, call{method: http.MethodPost, path: "/v1/me/closure", token: token, body: map[string]string{"password": testPassword}})
	requireProblem(t, again, http.StatusUnauthorized, "unauthenticated")
}
