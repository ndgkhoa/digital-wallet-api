package httpapi_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAudit_NamesTheClientOfARefusedLogin(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	a.register(t, "0912345678")

	response := a.do(t, call{
		method: http.MethodPost, path: "/v1/sessions", clientIP: "203.0.113.7", headers: map[string]string{"User-Agent": "wallet-app/2.1"},
		body: map[string]string{"phone_number": "0912345678", "password": "wrong password!"},
	})

	requireProblem(t, response, http.StatusUnauthorized, "invalid_credentials")
	var ip, agent string
	require.NoError(t, a.db.Pool().QueryRow(t.Context(),
		"SELECT host(client_ip), user_agent FROM audit_records WHERE action = 'user.login_refused'").Scan(&ip, &agent))
	require.Equal(t, "203.0.113.7", ip)
	require.Equal(t, "wallet-app/2.1", agent)
}
