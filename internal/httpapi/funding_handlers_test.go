package httpapi_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/bank"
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
	a.failInserts(t, "deposit_references")
	a.failInserts(t, "bank_callbacks")
	signature := bank.Sign([]byte(testBankSecret), a.clock.Now(), []byte(depositCallback))

	reference := a.do(t, call{method: http.MethodGet, path: "/v1/wallets/me/deposit-reference", token: c.token})
	callback := a.do(t, a.bankCallback(t, depositCallback, signature))

	requireProblem(t, reference, http.StatusInternalServerError, "internal_error")
	requireProblem(t, callback, http.StatusInternalServerError, "internal_error")
	require.NotContains(t, reference.Body.String()+callback.Body.String(), "injected failure")
}
