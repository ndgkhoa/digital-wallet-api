package httpapi

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
)

func (a api) token(t *testing.T, role identity.Role) string {
	t.Helper()
	token, err := a.tokens.Issue(identity.Actor{UserID: ids.New(), SessionID: ids.New(), Role: role})
	require.NoError(t, err)
	return token.Value
}

func (a api) earnFees(t *testing.T, amounts ...int64) (bank, revenue uuid.UUID) {
	t.Helper()
	bankAccount, err := a.ledger.SystemAccount(t.Context(), ledger.BankSettlement, money.VND)
	require.NoError(t, err)
	revenueAccount, err := a.ledger.SystemAccount(t.Context(), ledger.FeeRevenueAccounts()[0], money.VND)
	require.NoError(t, err)
	for _, minor := range amounts {
		amount, err := money.New(minor, money.VND)
		require.NoError(t, err)
		entry, err := ledger.NewEntry(ids.New(), "fee", ids.New().String(), ledger.Debit(bankAccount.ID(), amount), ledger.Credit(revenueAccount.ID(), amount))
		require.NoError(t, err)
		require.NoError(t, a.db.InTx(t.Context(), func(tx pgx.Tx) error {
			_, err := a.ledger.Post(t.Context(), tx, entry)
			return err
		}))
	}
	return bankAccount.ID(), revenueAccount.ID()
}

func TestLedgerAdmin_ShowsAccountsAndPagesPostings(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	_, revenue := a.earnFees(t, 100, 200, 300)
	support := a.token(t, identity.RoleSupport)

	account := a.do(t, call{method: http.MethodGet, path: "/v1/admin/ledger/accounts/" + revenue.String(), token: support})
	require.Equal(t, http.StatusOK, account.Code, account.Body.String())
	body := decode[map[string]any](t, account)
	require.Equal(t, "fee_revenue_00", body["code"])
	require.Equal(t, "600", body["balance"])

	path := "/v1/admin/ledger/accounts/" + revenue.String() + "/postings?limit=2"
	first := decode[map[string]any](t, a.do(t, call{method: http.MethodGet, path: path, token: support}))
	items := first["items"].([]any)
	require.Len(t, items, 2)
	require.Equal(t, "300", items[0].(map[string]any)["amount"])
	require.Equal(t, "credit", items[0].(map[string]any)["direction"])
	require.Equal(t, "600", items[0].(map[string]any)["balance_after"])

	second := decode[map[string]any](t, a.do(t, call{method: http.MethodGet, path: path + "&cursor=" + first["next_cursor"].(string), token: support}))
	require.Len(t, second["items"], 1)
	require.NotContains(t, second, "next_cursor")
}

func TestLedgerAdmin_Errors(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	_, revenue := a.earnFees(t)
	admin := a.token(t, identity.RoleAdmin)

	customer := a.do(t, call{method: http.MethodGet, path: "/v1/admin/ledger/accounts/" + revenue.String(), token: a.token(t, identity.RoleCustomer)})
	requireProblem(t, customer, http.StatusForbidden, "forbidden")
	missing := a.do(t, call{method: http.MethodGet, path: "/v1/admin/ledger/accounts/" + ids.New().String(), token: admin})
	requireProblem(t, missing, http.StatusNotFound, "not_found")
	badCursor := a.do(t, call{method: http.MethodGet, path: "/v1/admin/ledger/accounts/" + revenue.String() + "/postings?cursor=AAAAAAAAAAAAAAAAAAAAAA", token: admin})
	requireProblem(t, badCursor, http.StatusBadRequest, "validation_failed")
	tooMany := a.do(t, call{method: http.MethodGet, path: "/v1/admin/ledger/accounts/" + revenue.String() + "/postings?limit=101", token: admin})
	requireProblem(t, tooMany, http.StatusBadRequest, "validation_failed")
}
