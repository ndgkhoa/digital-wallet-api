package httpapi_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/hold"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/sample"
)

// paymentRequest is a merchant asking for amount over gRPC, as the merchant's QR code would carry it.
func (a api) paymentRequest(tb testing.TB, amount int64) string {
	tb.Helper()
	const shop = "spiffe://wallet/merchant/shop"
	_, err := a.identity.RegisterMerchant(tb.Context(), identity.RegisterCommand{
		PhoneNumber: "0902000001", FullName: sample.Get().TestData.MerchantName, Password: testPassword, PrivacyPolicyVersion: testPolicy,
	}, shop)
	require.NoError(tb, err)
	wallets, err := identity.NewWallets(a.db)
	require.NoError(tb, err)
	merchant, err := wallets.Merchant(tb.Context(), shop)
	require.NoError(tb, err)
	price, err := money.New(amount, money.VND)
	require.NoError(tb, err)
	created, err := a.holds.Create(tb.Context(), hold.CreateCommand{
		Merchant: merchant, IdempotencyKey: ids.New().String(), Amount: price, Description: sample.Get().TestData.PaymentDescription,
	})
	require.NoError(tb, err)
	return created.Hold.ID().String()
}

func approveCall(c customer, paymentID, key string) call {
	return call{
		method: http.MethodPost, path: "/v1/payments/" + paymentID + "/approve", token: c.token,
		headers: map[string]string{"Idempotency-Key": key, "Transaction-PIN": testPIN},
	}
}

func TestApprovePayment_HoldsTheMoneyAndReplays(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.customer(t, "0901000001", 1_000_000)
	id := a.paymentRequest(t, 300_000)
	key := ids.New().String()

	seen := a.do(t, call{method: http.MethodGet, path: "/v1/payments/" + id, token: c.token})
	first := a.do(t, approveCall(c, id, key))
	again := a.do(t, approveCall(c, id, key))

	require.Equal(t, http.StatusOK, seen.Code, seen.Body.String())
	pending := decode[map[string]any](t, seen)
	require.Equal(t, "pending", pending["status"])
	require.Equal(t, sample.Get().TestData.MerchantName, pending["merchant_name"])
	require.NotContains(t, pending, "authorized_at")
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	approved := decode[map[string]any](t, first)
	require.Equal(t, "authorized", approved["status"])
	require.Equal(t, "300000", approved["amount"])
	require.Contains(t, approved, "authorized_at")
	require.Equal(t, "true", again.Header().Get("Idempotent-Replayed"))
	account, err := a.ledger.Account(t.Context(), c.accountID)
	require.NoError(t, err)
	balance, err := account.Balance()
	require.NoError(t, err)
	require.Equal(t, int64(700_000), balance.Minor())
}

func TestApprovePayment_Rejects(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	payer := a.customer(t, "0901000001", 1_000_000)
	poor := a.customer(t, "0901000002", 100_000)
	id := a.paymentRequest(t, 300_000)
	tests := []struct {
		name       string
		request    call
		wantStatus int
		wantCode   string
	}{
		{name: "wrong PIN", request: func() call {
			c := approveCall(payer, id, ids.New().String())
			c.headers["Transaction-PIN"] = "111111"
			return c
		}(), wantStatus: http.StatusUnprocessableEntity, wantCode: "pin_incorrect"},
		{name: "no idempotency key", request: func() call {
			c := approveCall(payer, id, "")
			delete(c.headers, "Idempotency-Key")
			return c
		}(), wantStatus: http.StatusBadRequest, wantCode: "idempotency_key_missing"},
		{name: "more than the balance", request: approveCall(poor, id, ids.New().String()), wantStatus: http.StatusUnprocessableEntity, wantCode: "insufficient_funds"},
		{name: "unknown payment", request: approveCall(payer, ids.New().String(), ids.New().String()), wantStatus: http.StatusNotFound, wantCode: "not_found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response := a.do(t, tt.request)

			requireProblem(t, response, tt.wantStatus, tt.wantCode)
		})
	}
}

func TestApprovePayment_OnceOnlyAndThenOnlyThePayerSeesIt(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	payer := a.customer(t, "0901000001", 1_000_000)
	other := a.customer(t, "0901000002", 1_000_000)
	id := a.paymentRequest(t, 300_000)
	require.Equal(t, http.StatusOK, a.do(t, approveCall(payer, id, ids.New().String())).Code)

	twice := a.do(t, approveCall(payer, id, ids.New().String()))
	theirs := a.do(t, call{method: http.MethodGet, path: "/v1/payments/" + id, token: other.token})

	requireProblem(t, twice, http.StatusConflict, "invalid_state")
	requireProblem(t, theirs, http.StatusNotFound, "not_found")
}
