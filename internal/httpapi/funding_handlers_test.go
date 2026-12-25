package httpapi_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/bank"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
)

const depositCallback = `{"type":"deposit.received","transaction":{"id":"DP1","reference":"DEP-AAAAAAAAAA","amount":500000,"currency":"VND","status":"received","added_later":true}}`

func (a api) bankCallback(tb testing.TB, body, signature string) call {
	tb.Helper()
	return call{method: http.MethodPost, path: "/v1/bank/callbacks", rawBody: []byte(body), headers: map[string]string{bank.SignatureHeader: signature}}
}

func TestReceiveBankCallback_StoresTheSignedBytesOnce(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	signature := bank.Sign([]byte(testBankSecret), a.clock.Now(), []byte(depositCallback))

	first := a.do(t, a.bankCallback(t, depositCallback, signature))
	repeat := a.do(t, a.bankCallback(t, depositCallback, signature))

	require.Equal(t, http.StatusNoContent, first.Code, first.Body.String())
	require.Equal(t, http.StatusNoContent, repeat.Code, repeat.Body.String())
	var stored string
	var jobs int
	require.NoError(t, a.db.Pool().QueryRow(t.Context(), "SELECT payload->'transaction'->>'added_later' FROM bank_callbacks").Scan(&stored))
	require.NoError(t, a.db.Pool().QueryRow(t.Context(), "SELECT count(*) FROM river_job WHERE kind = 'deposit.reported'").Scan(&jobs))
	require.Equal(t, "true", stored, "fields the contract does not name are kept")
	require.Equal(t, 1, jobs)
}

func TestReceiveBankCallback_RefusesBadSignatures(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		signature func(a api) string
	}{
		{name: "missing", signature: func(api) string { return "" }},
		{name: "wrong secret", signature: func(a api) string {
			return bank.Sign([]byte("another-secret-0123456789abcdefgh"), a.clock.Now(), []byte(depositCallback))
		}},
		{name: "older than five minutes", signature: func(a api) string {
			return bank.Sign([]byte(testBankSecret), a.clock.Now().Add(-6*time.Minute), []byte(depositCallback))
		}},
		{name: "signed over other bytes", signature: func(a api) string {
			return bank.Sign([]byte(testBankSecret), a.clock.Now(), []byte(`{"type":"deposit.received","transaction":{"id":"DP2"}}`))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			a := newAPI(t)

			response := a.do(t, a.bankCallback(t, depositCallback, tt.signature(a)))

			requireProblem(t, response, http.StatusUnauthorized, "unauthenticated")
			var stored int
			require.NoError(t, a.db.Pool().QueryRow(t.Context(), "SELECT count(*) FROM bank_callbacks").Scan(&stored))
			require.Zero(t, stored)
		})
	}
}

func TestReceiveBankCallback_ValidatesTheBody(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	body := `{"type":"deposit.received","transaction":{}}`

	response := a.do(t, a.bankCallback(t, body, bank.Sign([]byte(testBankSecret), a.clock.Now(), []byte(body))))

	requireProblem(t, response, http.StatusBadRequest, "validation_failed")
}

func TestGetDepositReference_IsStablePerCustomer(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	first := a.customer(t, "0901000001", 0)
	second := a.customer(t, "0901000002", 0)
	get := func(c customer) string {
		response := a.do(t, call{method: http.MethodGet, path: "/v1/wallets/me/deposit-reference", token: c.token})
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		return decode[map[string]string](t, response)["reference"]
	}

	reference := get(first)

	require.Regexp(t, `^DEP-[A-Z2-7]{10}$`, reference)
	require.Equal(t, reference, get(first))
	require.NotEqual(t, reference, get(second))
}

func TestFundingHandlers_HideDatabaseFailures(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.customer(t, "0901000001", 0)
	a.database.FailOn(t, "INSERT", "deposit_references")
	a.database.FailOn(t, "INSERT", "bank_callbacks")
	signature := bank.Sign([]byte(testBankSecret), a.clock.Now(), []byte(depositCallback))

	reference := a.do(t, call{method: http.MethodGet, path: "/v1/wallets/me/deposit-reference", token: c.token})
	callback := a.do(t, a.bankCallback(t, depositCallback, signature))

	requireProblem(t, reference, http.StatusInternalServerError, "internal_error")
	requireProblem(t, callback, http.StatusInternalServerError, "internal_error")
	require.NotContains(t, reference.Body.String()+callback.Body.String(), "injected failure")
}

func withdrawalCall(c customer, amount, key string) call {
	return call{
		method: http.MethodPost, path: "/v1/withdrawals", token: c.token,
		headers: map[string]string{"Idempotency-Key": key, "Transaction-PIN": testPIN},
		body:    map[string]any{"amount": amount, "currency": "VND", "bank_account": map[string]string{"account_number": "0123456789"}},
	}
}

func TestCreateWithdrawal_AcceptsAndReplays(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.customer(t, "0901000001", 1_000_000)
	key := ids.New().String()

	first := a.do(t, withdrawalCall(c, "400000", key))
	again := a.do(t, withdrawalCall(c, "400000", key))

	require.Equal(t, http.StatusAccepted, first.Code, first.Body.String())
	body := decode[map[string]any](t, first)
	require.Equal(t, "pending", body["status"])
	require.Equal(t, "400000", body["amount"])
	require.Equal(t, "6789", body["bank_account_last4"])
	require.NotContains(t, first.Body.String(), "0123456789")
	require.Equal(t, "/v1/withdrawals/"+body["id"].(string), first.Header().Get("Location"))
	require.Equal(t, http.StatusAccepted, again.Code)
	require.Equal(t, "true", again.Header().Get("Idempotent-Replayed"))
	require.Equal(t, body["id"], decode[map[string]any](t, again)["id"])
}

func TestCreateWithdrawal_RefusesMoreThanTheBalance(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.customer(t, "0901000001", 100_000)

	response := a.do(t, withdrawalCall(c, "400000", ids.New().String()))

	requireProblem(t, response, http.StatusUnprocessableEntity, "insufficient_funds")
}

func TestGetWithdrawal_OnlyTheOwnerSeesIt(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	owner, other := a.customer(t, "0901000001", 1_000_000), a.customer(t, "0901000002", 0)
	created := decode[map[string]any](t, a.do(t, withdrawalCall(owner, "100000", ids.New().String())))
	path := "/v1/withdrawals/" + created["id"].(string)

	mine := a.do(t, call{method: http.MethodGet, path: path, token: owner.token})
	theirs := a.do(t, call{method: http.MethodGet, path: path, token: other.token})

	require.Equal(t, http.StatusOK, mine.Code, mine.Body.String())
	require.Equal(t, created["reference"], decode[map[string]any](t, mine)["reference"])
	requireProblem(t, theirs, http.StatusNotFound, "not_found")
}

func TestCreateWithdrawal_Rejects(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.customer(t, "0901000001", 1_000_000)
	tests := []struct {
		name       string
		change     func(*call)
		wantStatus int
		wantCode   string
	}{
		{name: "currency not enabled", change: func(c *call) { c.body.(map[string]any)["currency"] = "USD" }, wantStatus: http.StatusUnprocessableEntity, wantCode: "currency_not_supported"},
		{name: "wrong PIN", change: func(c *call) { c.headers["Transaction-PIN"] = "111111" }, wantStatus: http.StatusUnprocessableEntity, wantCode: "pin_incorrect"},
		{name: "no PIN", change: func(c *call) { delete(c.headers, "Transaction-PIN") }, wantStatus: http.StatusBadRequest, wantCode: "pin_required"},
		{name: "letters in the account", change: func(c *call) {
			c.body.(map[string]any)["bank_account"] = map[string]string{"account_number": "01234ABC"}
		}, wantStatus: http.StatusBadRequest, wantCode: "validation_failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := withdrawalCall(c, "100000", ids.New().String())
			tt.change(&request)

			response := a.do(t, request)

			requireProblem(t, response, tt.wantStatus, tt.wantCode)
		})
	}
}
