package httpapi_test

import (
	"net/http"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/require"

	contract "github.com/ndgkhoa/digital-wallet-api/api"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

var pathParameter = regexp.MustCompile(`\{[^}]+\}`)

// It walks the OpenAPI document, so new bearer operations are covered.
func TestEverySecuredOperation_RejectsCallsWithoutAValidToken(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	spec, err := contract.Spec()
	require.NoError(t, err)
	tokens := []struct{ name, value string }{
		{name: "no token"}, {name: "garbage", value: "not-a-jwt"}, {name: "foreign key", value: foreignToken(t)},
	}

	secured := 0
	for path, item := range spec.Paths.Map() {
		for method, op := range item.Operations() {
			security := spec.Security
			if op.Security != nil {
				security = *op.Security
			}
			if !slices.ContainsFunc(security, func(r openapi3.SecurityRequirement) bool { _, ok := r["bearerAuth"]; return ok }) {
				continue
			}
			secured++
			roles, ok := op.Extensions["x-roles"].([]any)
			require.True(t, ok && len(roles) > 0, "%s %s declares no x-roles", method, path)
			target := pathParameter.ReplaceAllString(path, ids.New().String())
			for _, token := range tokens {
				t.Run(method+" "+path+" with "+token.name, func(t *testing.T) {
					response := a.do(t, call{method: method, path: target, token: token.value})

					requireProblem(t, response, http.StatusUnauthorized, "unauthenticated")
					require.Equal(t, "Bearer", response.Header().Get("WWW-Authenticate"))
				})
			}
		}
	}
	require.Positive(t, secured)
}

func TestAuthentication_RejectsRolesTheOperationDoesNotList(t *testing.T) {
	t.Parallel()
	a := newAPI(t)

	response := a.do(t, call{method: http.MethodGet, path: "/v1/admin/ledger/accounts/" + ids.New().String(), token: a.token(t, identity.RoleCustomer)})

	requireProblem(t, response, http.StatusForbidden, "forbidden")
}

func TestAuthentication_SchemeIgnoresCase(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	a.register(t, "0912345678")
	token := a.login(t, "0912345678")["access_token"].(string)
	tests := []struct {
		name          string
		authorization string
		want          int
	}{
		{name: "lowercase scheme", authorization: "bearer " + token, want: http.StatusOK},
		{name: "uppercase scheme", authorization: "BEARER " + token, want: http.StatusOK},
		{name: "another scheme", authorization: "Basic " + token, want: http.StatusUnauthorized},
		{name: "scheme only", authorization: "Bearer", want: http.StatusUnauthorized},
		{name: "empty token", authorization: "Bearer ", want: http.StatusUnauthorized},
		{name: "token without scheme", authorization: token, want: http.StatusUnauthorized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			response := a.do(t, call{method: http.MethodGet, path: "/v1/me", headers: map[string]string{"Authorization": tt.authorization}})

			require.Equal(t, tt.want, response.Code, response.Body.String())
		})
	}
}

func foreignToken(tb testing.TB) string {
	tb.Helper()
	other := newTokensForTest(tb, testkit.NewClock(time.Date(2026, 12, 19, 8, 0, 0, 0, time.UTC)))
	token, err := other.Issue(identity.Actor{UserID: ids.New(), SessionID: ids.New(), Role: identity.RoleAdmin})
	require.NoError(tb, err)
	return token.Value
}
