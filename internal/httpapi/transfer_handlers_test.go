package httpapi

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/httpserver"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
)

func TestTransfers_SendReplayListGetAndStatement(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	alice, bob := a.customer(t, "0912345678", 1_000_000), a.customer(t, "0987654321", 0)
	key := ids.New().String()

	created := a.do(t, transferCall(alice, "0987654321", "333333", key))
	require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
	require.Empty(t, created.Header().Get("Idempotent-Replayed"))
	body := decode[map[string]any](t, created)
	require.Equal(t, "completed", body["status"])
	require.Equal(t, "1667", body["fee"])
	require.Equal(t, bob.walletID, body["recipient_wallet_id"])

	replayed := a.do(t, transferCall(alice, "0987654321", "333333", key))
	require.Equal(t, http.StatusCreated, replayed.Code)
	require.Equal(t, "true", replayed.Header().Get("Idempotent-Replayed"))
	require.Equal(t, body, decode[map[string]any](t, replayed))

	got := a.do(t, call{method: http.MethodGet, path: "/v1/transfers/" + body["id"].(string), token: bob.token})
	require.Equal(t, http.StatusOK, got.Code, got.Body.String())
	list := decode[map[string]any](t, a.do(t, call{method: http.MethodGet, path: "/v1/transfers?limit=1", token: alice.token}))
	require.Len(t, list["items"], 1)
	require.NotContains(t, list, "next_cursor")

	statement := decode[map[string]any](t, a.do(t, call{method: http.MethodGet, path: "/v1/wallets/me/statement", token: alice.token}))
	items := statement["items"].([]any)
	require.Len(t, items, 2)
	require.Equal(t, "665000", items[0].(map[string]any)["balance_after"])
	require.Equal(t, "debit", items[0].(map[string]any)["direction"])
	require.NotContains(t, a.logs.String(), testPIN)
}

func TestTransfers_Errors(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	alice := a.customer(t, "0912345678", 100_000)
	a.customer(t, "0987654321", 0)

	noKey := transferCall(alice, "0987654321", "1000", "")
	delete(noKey.headers, "Idempotency-Key")
	requireProblem(t, a.do(t, noKey), http.StatusBadRequest, "idempotency_key_missing")
	noPIN := transferCall(alice, "0987654321", "1000", ids.New().String())
	delete(noPIN.headers, "Transaction-PIN")
	requireProblem(t, a.do(t, noPIN), http.StatusBadRequest, "pin_required")

	key := ids.New().String()
	requireProblem(t, a.do(t, transferCall(alice, "0987654321", "100000", key)), http.StatusUnprocessableEntity, "insufficient_funds")
	requireProblem(t, a.do(t, transferCall(alice, "0987654321", "100000", key)), http.StatusUnprocessableEntity, "insufficient_funds")
	requireProblem(t, a.do(t, transferCall(alice, "0987654321", "50000", key)), http.StatusUnprocessableEntity, "idempotency_key_reused")
	requireProblem(t, a.do(t, transferCall(alice, "0933333333", "1000", ids.New().String())), http.StatusUnprocessableEntity, "recipient_not_found")
	requireProblem(t, a.do(t, transferCall(alice, "0912345678", "1000", ids.New().String())), http.StatusUnprocessableEntity, "same_wallet")
	requireProblem(t, a.do(t, transferCall(alice, "0987654321", "20000001", ids.New().String())), http.StatusUnprocessableEntity, "limit_exceeded")

	usd := transferCall(alice, "0987654321", "1000", ids.New().String())
	usd.body.(map[string]any)["currency"] = "USD"
	requireProblem(t, a.do(t, usd), http.StatusUnprocessableEntity, "currency_not_supported")

	missing := a.do(t, call{method: http.MethodGet, path: "/v1/transfers/" + ids.New().String(), token: alice.token})
	requireProblem(t, missing, http.StatusNotFound, "not_found")
}

func TestTransfers_WrongPINCountsDownThenLocks(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	alice := a.customer(t, "0912345678", 100_000)
	a.customer(t, "0987654321", 0)
	wrong := func() call {
		c := transferCall(alice, "0987654321", "1000", ids.New().String())
		c.headers["Transaction-PIN"] = "000111"
		return c
	}

	for left := 4; left >= 1; left-- {
		response := a.do(t, wrong())
		requireProblem(t, response, http.StatusUnprocessableEntity, "pin_incorrect")
		require.Equal(t, left, *decode[httpserver.Problem](t, response).AttemptsLeft)
	}
	locked := a.do(t, wrong())
	requireProblem(t, locked, http.StatusLocked, "pin_locked")
	require.Equal(t, "900", locked.Header().Get("Retry-After"))
	requireProblem(t, a.do(t, transferCall(alice, "0987654321", "1000", ids.New().String())), http.StatusLocked, "pin_locked")
}
