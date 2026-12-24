package httpapi_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/reconcile"
	"github.com/ndgkhoa/digital-wallet-api/internal/sample"
)

const breaksPath = "/v1/admin/settlement-breaks"

// staff is a signed-in staff user who exists in the database, as resolutions and audit rows name them.
type staff struct {
	id    uuid.UUID
	token string
}

func (a api) staff(tb testing.TB, role identity.Role, phone string) staff {
	tb.Helper()
	id := ids.New()
	_, err := a.db.Pool().Exec(tb.Context(), `INSERT INTO users (id, phone_number, full_name, password_hash, role, privacy_policy_version, consented_at)
		VALUES ($1, $2, $4, 'x', $3, $5, now())`, id, phone, string(role), sample.Get().TestData.StaffName, sample.Get().PrivacyPolicyVersion)
	require.NoError(tb, err)
	token, err := a.tokens.Issue(identity.Actor{UserID: id, SessionID: ids.New(), Role: role})
	require.NoError(tb, err)
	return staff{id: id, token: token.Value}
}

// breaks imports a file of 18 December that the ledger knows nothing of: each line is a break.
func (a api) breaks(tb testing.TB, lines int) []string {
	tb.Helper()
	var data strings.Builder
	data.WriteString(reconcile.Header + "\n")
	for i := range lines {
		fmt.Fprintf(&data, "2026-12-18,DP%02d,deposit,DEP-ABCDEFGHIJ,%d,VND\n", i, 100_000+i)
	}
	date := time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)
	_, err := a.reconcile.Import(tb.Context(), date, reconcile.Upload, []byte(data.String()))
	require.NoError(tb, err)
	_, err = a.reconcile.Run(tb.Context(), date)
	require.NoError(tb, err)
	breaks, err := a.reconcile.List(tb.Context(), reconcile.Filter{Limit: 100})
	require.NoError(tb, err)
	out := make([]string, len(breaks))
	for i, b := range breaks {
		out[i] = b.ID().String()
	}
	return out
}

func TestSettlementBreaks_ACorrectionNeedsASecondOperator(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	id := a.breaks(t, 1)[0]
	maker, checker := a.staff(t, identity.RoleOperator, "+84900000101"), a.staff(t, identity.RoleAdmin, "+84900000102")
	path := breaksPath + "/" + id

	assigned := a.do(t, call{method: http.MethodPost, path: path + "/assign", token: maker.token, body: map[string]string{"assignee_id": maker.id.String()}})
	require.Equal(t, http.StatusOK, assigned.Code, assigned.Body.String())
	proposed := a.do(t, call{method: http.MethodPost, path: path + "/resolve", token: maker.token, body: map[string]any{
		"reason":     "deposit nobody booked",
		"adjustment": map[string]string{"amount": "100000", "currency": "VND", "effect": "bank_has_more", "counterpart": "suspense"},
	}})
	require.Equal(t, http.StatusOK, proposed.Code, proposed.Body.String())
	own := a.do(t, call{method: http.MethodPost, path: path + "/approve", token: maker.token, headers: map[string]string{"Idempotency-Key": "approve-key-000001"}})
	approved := a.do(t, call{method: http.MethodPost, path: path + "/approve", token: checker.token, headers: map[string]string{"Idempotency-Key": "approve-key-000002"}})
	replayed := a.do(t, call{method: http.MethodPost, path: path + "/approve", token: checker.token, headers: map[string]string{"Idempotency-Key": "approve-key-000002"}})
	again := a.do(t, call{method: http.MethodPost, path: path + "/reject", token: checker.token, body: map[string]string{"reason": "too late"}})

	require.Equal(t, maker.id.String(), decode[map[string]any](t, assigned)["assignee_id"])
	pending := decode[map[string]any](t, proposed)
	require.Equal(t, "pending_approval", pending["status"])
	require.Equal(t, map[string]any{"amount": "100000", "currency": "VND", "effect": "bank_has_more", "counterpart": "suspense"}, pending["adjustment"])
	requireProblem(t, own, http.StatusForbidden, "second_operator_required")
	require.Equal(t, http.StatusOK, approved.Code, approved.Body.String())
	body := decode[map[string]any](t, approved)
	require.Equal(t, "resolved", body["status"])
	require.Equal(t, checker.id.String(), body["approved_by"])
	require.Equal(t, maker.id.String(), body["resolved_by"])
	require.NotEmpty(t, body["entry_id"])
	require.Equal(t, "missing_in_ledger", body["type"])
	require.Equal(t, "2026-12-18", body["business_date"])
	require.Equal(t, "100000", body["bank_amount"])
	require.NotContains(t, body, "ledger_amount", "the ledger never booked it")
	require.Equal(t, http.StatusOK, replayed.Code)
	require.Equal(t, "true", replayed.Header().Get("Idempotent-Replayed"))
	require.Equal(t, body, decode[map[string]any](t, replayed))
	requireProblem(t, again, http.StatusConflict, "invalid_state")
}

func TestSettlementBreaks_ListAndGet(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	ids := a.breaks(t, 3)
	support := a.token(t, identity.RoleSupport)
	operator := a.staff(t, identity.RoleOperator, "+84900000101")
	resolved := a.do(t, call{method: http.MethodPost, path: breaksPath + "/" + ids[0] + "/resolve", token: operator.token, body: map[string]string{"reason": "bank test"}})
	require.Equal(t, http.StatusOK, resolved.Code, resolved.Body.String())

	first := a.do(t, call{method: http.MethodGet, path: breaksPath + "?limit=2", token: support})
	page := decode[map[string]any](t, first)
	second := a.do(t, call{method: http.MethodGet, path: breaksPath + "?limit=2&cursor=" + page["next_cursor"].(string), token: support})
	open := a.do(t, call{method: http.MethodGet, path: breaksPath + "?status=open&type=missing_in_ledger&business_date=2026-12-18", token: support})
	otherDay := a.do(t, call{method: http.MethodGet, path: breaksPath + "?business_date=2026-12-17", token: support})
	one := a.do(t, call{method: http.MethodGet, path: breaksPath + "/" + ids[0], token: support})

	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	require.Len(t, page["items"], 2)
	last := decode[map[string]any](t, second)
	require.Len(t, last["items"], 1)
	require.NotContains(t, last, "next_cursor")
	require.Len(t, decode[map[string]any](t, open)["items"], 2)
	require.Empty(t, decode[map[string]any](t, otherDay)["items"])
	got := decode[map[string]any](t, one)
	require.Equal(t, ids[0], got["id"])
	require.Equal(t, "resolved", got["status"])
	require.Equal(t, "bank test", got["reason"])
	require.NotContains(t, got, "adjustment")
}

func TestSettlementBreaks_Reject(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	path := breaksPath + "/" + a.breaks(t, 1)[0]
	maker, checker := a.staff(t, identity.RoleOperator, "+84900000101"), a.staff(t, identity.RoleOperator, "+84900000102")
	proposed := a.do(t, call{method: http.MethodPost, path: path + "/resolve", token: maker.token, body: map[string]any{
		"reason":     "bank fee",
		"adjustment": map[string]string{"amount": "100000", "currency": "VND", "effect": "bank_has_more", "counterpart": "reconciliation_adjustments"},
	}})
	require.Equal(t, http.StatusOK, proposed.Code, proposed.Body.String())

	rejected := a.do(t, call{method: http.MethodPost, path: path + "/reject", token: checker.token, body: map[string]string{"reason": "customer money goes to suspense"}})

	require.Equal(t, http.StatusOK, rejected.Code, rejected.Body.String())
	body := decode[map[string]any](t, rejected)
	require.Equal(t, "open", body["status"])
	require.NotContains(t, body, "adjustment")
	require.NotContains(t, body, "reason")
}

func TestSettlementBreaks_Refuses(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	path := breaksPath + "/" + a.breaks(t, 1)[0]
	operator := a.staff(t, identity.RoleOperator, "+84900000101")
	support := a.token(t, identity.RoleSupport)
	customer := a.token(t, identity.RoleCustomer)
	tests := []struct {
		name       string
		call       call
		wantStatus int
		wantCode   string
	}{
		{name: "a customer lists breaks", call: call{method: http.MethodGet, path: breaksPath, token: customer}, wantStatus: http.StatusForbidden, wantCode: "forbidden"},
		{name: "support resolves a break", call: call{method: http.MethodPost, path: path + "/resolve", token: support, body: map[string]string{"reason": "x"}}, wantStatus: http.StatusForbidden, wantCode: "forbidden"},
		{name: "an unknown break", call: call{method: http.MethodGet, path: breaksPath + "/" + ids.New().String(), token: support}, wantStatus: http.StatusNotFound, wantCode: "not_found"},
		{name: "an assignee who is not staff", call: call{method: http.MethodPost, path: path + "/assign", token: operator.token, body: map[string]string{"assignee_id": ids.New().String()}}, wantStatus: http.StatusBadRequest, wantCode: "validation_failed"},
		{name: "an unknown effect", call: call{method: http.MethodPost, path: path + "/resolve", token: operator.token, body: map[string]any{
			"reason": "fee", "adjustment": map[string]string{"amount": "1", "currency": "VND", "effect": "sideways", "counterpart": "suspense"},
		}}, wantStatus: http.StatusBadRequest, wantCode: "validation_failed"},
		{name: "a correction in another currency", call: call{method: http.MethodPost, path: path + "/resolve", token: operator.token, body: map[string]any{
			"reason": "fee", "adjustment": map[string]string{"amount": "1", "currency": "USD", "effect": "bank_has_more", "counterpart": "suspense"},
		}}, wantStatus: http.StatusUnprocessableEntity, wantCode: "currency_not_supported"},
		{name: "a reason with a newline", call: call{method: http.MethodPost, path: path + "/resolve", token: operator.token, body: map[string]string{"reason": "a\nb"}}, wantStatus: http.StatusBadRequest, wantCode: "validation_failed"},
		{name: "approval without a key", call: call{method: http.MethodPost, path: path + "/approve", token: operator.token}, wantStatus: http.StatusBadRequest, wantCode: "idempotency_key_missing"},
		{name: "approval of an open break", call: call{method: http.MethodPost, path: path + "/approve", token: operator.token, headers: map[string]string{"Idempotency-Key": "approve-key-000001"}}, wantStatus: http.StatusConflict, wantCode: "invalid_state"},
		{name: "a cursor this API never gave", call: call{method: http.MethodGet, path: breaksPath + "?cursor=AAAAAAAAAAAAAAAAAAAAAA", token: support}, wantStatus: http.StatusBadRequest, wantCode: "validation_failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response := a.do(t, tt.call)

			requireProblem(t, response, tt.wantStatus, tt.wantCode)
		})
	}
}
