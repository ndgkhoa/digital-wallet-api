package httpapi_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"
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
	require.Equal(t, "/v1/transfers/"+body["id"].(string), created.Header().Get("Location"))

	replayed := a.do(t, transferCall(alice, "0987654321", "333333", key))
	require.Equal(t, http.StatusCreated, replayed.Code)
	require.Equal(t, "true", replayed.Header().Get("Idempotent-Replayed"))
	require.Equal(t, body, decode[map[string]any](t, replayed))
	require.NoError(t, testutil.GatherAndCompare(a.registry, strings.NewReader(`
# HELP wallet_transfer_amount_minor_total Value of the transfers completed, in minor units, by currency.
# TYPE wallet_transfer_amount_minor_total counter
wallet_transfer_amount_minor_total{currency="VND"} 333333
# HELP wallet_transfers_total Transfers completed, by currency.
# TYPE wallet_transfers_total counter
wallet_transfers_total{currency="VND"} 1
`), "wallet_transfers_total", "wallet_transfer_amount_minor_total"), "the replay counts nothing")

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

func TestTransfers_PagesShowFailuresAndAcceptWalletIDs(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	alice, bob := a.customer(t, "0912345678", 100_000), a.customer(t, "0987654321", 0)
	byWallet := transferCall(alice, "", "1000", ids.New().String())
	byWallet.body.(map[string]any)["recipient"] = map[string]string{"wallet_id": bob.walletID}
	require.Equal(t, http.StatusCreated, a.do(t, byWallet).Code)
	a.do(t, transferCall(alice, "0987654321", "500000", ids.New().String()))

	first := decode[map[string]any](t, a.do(t, call{method: http.MethodGet, path: "/v1/transfers?limit=1", token: alice.token}))
	rejected := first["items"].([]any)[0].(map[string]any)
	require.Equal(t, "rejected", rejected["status"])
	require.Equal(t, "insufficient_funds", rejected["failure_code"])
	next := decode[map[string]any](t, a.do(t, call{method: http.MethodGet, path: "/v1/transfers?limit=1&cursor=" + first["next_cursor"].(string), token: alice.token}))
	require.Equal(t, bob.walletID, next["items"].([]any)[0].(map[string]any)["recipient_wallet_id"])

	for _, path := range []string{"/v1/wallets/me/statement", "/v1/transfers"} {
		bad := a.do(t, call{method: http.MethodGet, path: path + "?cursor=AAAAAAAAAAAAAAAAAAAAAA", token: alice.token})
		requireProblem(t, bad, http.StatusBadRequest, "validation_failed")
	}
	tooBig := a.do(t, transferCall(alice, "0987654321", "9999999999999999999", ids.New().String()))
	requireProblem(t, tooBig, http.StatusUnprocessableEntity, "amount_out_of_range")
}

func TestTransfers_QuoteShowsTheRecipientAndWhatItCosts(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	alice := a.customer(t, "0912345678", 1_000_000)
	bob := a.customer(t, "0987654321", 0)
	quote := func(recipient map[string]any, amount, currency string) call {
		return call{
			method: http.MethodPost, path: "/v1/transfers/quote", token: alice.token,
			body: map[string]any{"recipient": recipient, "amount": amount, "currency": currency},
		}
	}

	byPhone := a.do(t, quote(map[string]any{"phone_number": "0987654321"}, "333333", "VND"))
	require.Equal(t, http.StatusOK, byPhone.Code, byPhone.Body.String())
	body := decode[map[string]any](t, byPhone)
	byWallet := decode[map[string]any](t, a.do(t, quote(map[string]any{"wallet_id": bob.walletID}, "333333", "VND")))

	require.Equal(t, bob.walletID, body["recipient_wallet_id"])
	require.NotEmpty(t, body["recipient_name"])
	require.Equal(t, "333333", body["amount"])
	require.Equal(t, "1667", body["fee"])
	require.Equal(t, "335000", body["total"])
	require.Equal(t, body, byWallet)
	requireProblem(t, a.do(t, quote(map[string]any{"phone_number": "0933333333"}, "1000", "VND")), http.StatusUnprocessableEntity, "recipient_not_found")
	requireProblem(t, a.do(t, quote(map[string]any{"phone_number": "0912345678"}, "1000", "VND")), http.StatusUnprocessableEntity, "same_wallet")
	requireProblem(t, a.do(t, quote(map[string]any{"phone_number": "0987654321"}, "1000", "USD")), http.StatusUnprocessableEntity, "currency_not_supported")
	requireProblem(t, a.do(t, quote(map[string]any{"phone_number": "0987654321"}, "20000001", "VND")), http.StatusUnprocessableEntity, "limit_exceeded")
	requireProblem(t, a.do(t, quote(map[string]any{"phone_number": "0987654321"}, "9000000000000000000", "VND")), http.StatusUnprocessableEntity, "amount_out_of_range")
	requireProblem(t, a.do(t, quote(map[string]any{"phone_number": "0987654321"}, "9999999999999999999", "VND")), http.StatusUnprocessableEntity, "amount_out_of_range")
	statement := decode[map[string]any](t, a.do(t, call{method: http.MethodGet, path: "/v1/wallets/me/statement", token: alice.token}))
	require.Len(t, statement["items"], 1, "a quote posts nothing")
}
