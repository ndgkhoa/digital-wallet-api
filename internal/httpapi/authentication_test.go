package httpapi

import (
	"net/http"
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/httpapi/gen"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

var pathParameter = regexp.MustCompile(`\{[^}]+\}`)

// TestEverySecuredOperation_RejectsCallsWithoutAValidToken walks the OpenAPI document, so a new operation is covered when it is added.
func TestEverySecuredOperation_RejectsCallsWithoutAValidToken(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	spec, err := gen.GetSpec()
	require.NoError(t, err)
	foreign := foreignToken(t)

	secured := 0
	for path, item := range spec.Paths.Map() {
		for method, op := range item.Operations() {
			security := spec.Security
			if op.Security != nil {
				security = *op.Security
			}
			if len(security) == 0 {
				continue
			}
			secured++
			roles, ok := op.Extensions[rolesExtension].([]any)
			require.True(t, ok && len(roles) > 0, "%s %s declares no x-roles", method, path)
			target := pathParameter.ReplaceAllString(path, ids.New().String())
			for name, token := range map[string]string{"no token": "", "garbage": "not-a-jwt", "foreign key": foreign} {
				response := a.do(t, call{method: method, path: target, token: token})
				requireProblem(t, response, http.StatusUnauthorized, "unauthenticated")
				require.Equal(t, "Bearer", response.Header().Get("WWW-Authenticate"), "%s %s with %s", method, path, name)
			}
		}
	}
	require.Positive(t, secured)
}

func TestAuthentication_RejectsRolesTheOperationDoesNotList(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	spec, err := gen.GetSpec()
	require.NoError(t, err)
	spec.Paths.Find("/v1/me").Get.Extensions[rolesExtension] = []any{"admin"}
	validate, err := ValidateRequests(spec, authenticate(a.tokens))
	require.NoError(t, err)
	token, err := a.tokens.Issue(identity.Actor{UserID: ids.New(), SessionID: ids.New(), Role: identity.RoleCustomer})
	require.NoError(t, err)

	c, response := testContext(t, http.MethodGet, "/v1/me", "Bearer "+token.Value)
	validate(c)

	requireProblem(t, response, http.StatusForbidden, "forbidden")
}

func foreignToken(t *testing.T) string {
	t.Helper()
	other := newTokensForTest(t, testkit.NewClock(time.Date(2026, 12, 19, 8, 0, 0, 0, time.UTC)))
	token, err := other.Issue(identity.Actor{UserID: ids.New(), SessionID: ids.New(), Role: identity.RoleAdmin})
	require.NoError(t, err)
	return token.Value
}

func TestAuthentication_SchemeIgnoresCase(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	spec, err := gen.GetSpec()
	require.NoError(t, err)
	validate, err := ValidateRequests(spec, authenticate(a.tokens))
	require.NoError(t, err)
	token := a.token(t, identity.RoleCustomer)

	for _, header := range []string{"bearer " + token, "BEARER " + token} {
		c, response := testContext(t, http.MethodGet, "/v1/me", header)
		validate(c)
		require.False(t, c.IsAborted(), response.Body.String())
	}
	for _, header := range []string{"Basic " + token, "Bearer", "Bearer ", token} {
		c, response := testContext(t, http.MethodGet, "/v1/me", header)
		validate(c)
		requireProblem(t, response, http.StatusUnauthorized, "unauthenticated")
	}
}
