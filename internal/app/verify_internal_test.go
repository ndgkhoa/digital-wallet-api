package app

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/sample"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

// simulatorTotals serves a fixed /v1/totals, as the bank simulator would.
func simulatorTotals(t *testing.T, body string) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func TestVerify_ChecksTheInvariants(t *testing.T) {
	database := testkit.Postgres(t)
	t.Setenv("WALLET_DB_URL", database.AppURL)
	cfg, err := LoadConfig()
	require.NoError(t, err)
	var logs bytes.Buffer

	require.NoError(t, Verify(t.Context(), cfg, Info{Stdout: &logs}, VerifyOptions{SimulatorURL: simulatorTotals(t, `{"deposited":0,"paid_out":0}`)}))
	require.Contains(t, logs.String(), `"msg":"invariants hold"`)
	require.Contains(t, logs.String(), `"bank_totals":"match"`)

	bankAhead := Verify(t.Context(), cfg, Info{Stdout: &logs}, VerifyOptions{SimulatorURL: simulatorTotals(t, `{"deposited":250000,"paid_out":0}`)})
	require.ErrorIs(t, bankAhead, ErrLedgerInconsistent, "a deposit the bank took and the wallet never booked")

	database.AsOwner(t, `INSERT INTO users (id, phone_number, full_name, password_hash, role, privacy_policy_version, consented_at)
		VALUES ('01a29e00-0000-7000-8000-000000000001', '+84900000099', $1, 'x', 'customer', $2, now())`,
		sample.Get().TestData.CustomerName, sample.Get().PrivacyPolicyVersion)
	database.AsOwner(t, `INSERT INTO idempotency_keys (user_id, key, operation, request_hash, result_id, created_at, updated_at)
		VALUES ('01a29e00-0000-7000-8000-000000000001', 'key-0000000000000001', 'transfer', decode(repeat('00', 32), 'hex'),
		'01a29e00-0000-7000-8000-0000000000ff', now(), now())`)
	database.AsOwner(t, "UPDATE ledger_accounts SET credits = credits + 1 WHERE code = 'suspense'")

	err = Verify(t.Context(), cfg, Info{Stdout: &logs}, VerifyOptions{})
	require.ErrorIs(t, err, ErrLedgerInconsistent)
	require.Contains(t, logs.String(), `"mismatched_accounts":1`)
	require.Contains(t, logs.String(), `"transfer_keys_without_transfer":1`, "an acknowledged transfer that does not exist")
	require.ErrorContains(t, Verify(t.Context(), Config{}, Info{}, VerifyOptions{}), "WALLET_DB_URL")
}

func TestVerify_ReportsWhatItCannotReach(t *testing.T) {
	database := testkit.Postgres(t)
	t.Setenv("WALLET_DB_URL", database.AppURL)
	cfg, err := LoadConfig()
	require.NoError(t, err)

	noSimulator := Verify(t.Context(), cfg, Info{Stdout: &bytes.Buffer{}}, VerifyOptions{SimulatorURL: "http://127.0.0.1:1"})
	badSimulator := Verify(t.Context(), cfg, Info{Stdout: &bytes.Buffer{}}, VerifyOptions{SimulatorURL: simulatorTotals(t, `not json`)})
	t.Setenv("WALLET_DB_URL", "postgres://wallet_app:x@127.0.0.1:1/wallet?sslmode=disable")
	t.Setenv("WALLET_DB_CONNECT_TIMEOUT", "1s")
	cfg, err = LoadConfig()
	require.NoError(t, err)
	noDatabase := Verify(t.Context(), cfg, Info{Stdout: &bytes.Buffer{}}, VerifyOptions{})

	require.ErrorContains(t, noSimulator, "read the simulator's totals")
	require.ErrorContains(t, badSimulator, "decode the simulator's totals")
	require.ErrorContains(t, noDatabase, "127.0.0.1:1")
}

func TestVerify_FailsWhenATableOrTheSimulatorCannotBeRead(t *testing.T) {
	database := testkit.Postgres(t)
	t.Setenv("WALLET_DB_URL", database.AppURL)
	cfg, err := LoadConfig()
	require.NoError(t, err)
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "restarting", http.StatusServiceUnavailable)
	}))
	t.Cleanup(failing.Close)
	verify := func(simulatorURL string) error {
		return Verify(t.Context(), cfg, Info{Stdout: &bytes.Buffer{}}, VerifyOptions{SimulatorURL: simulatorURL})
	}

	unavailable := verify(failing.URL)
	badURL := verify("http://[::1")
	database.AsOwner(t, "REVOKE SELECT ON deposits FROM wallet_app")
	noDeposits := verify(simulatorTotals(t, `{"deposited":0,"paid_out":0}`))
	database.AsOwner(t, "REVOKE SELECT ON withdrawals FROM wallet_app")
	noWithdrawals := verify("")
	database.AsOwner(t, "REVOKE SELECT ON transfers FROM wallet_app")
	noTransfers := verify("")

	require.ErrorContains(t, unavailable, "503")
	require.ErrorContains(t, badURL, "build simulator request")
	require.ErrorContains(t, noDeposits, "deposits")
	require.ErrorContains(t, noWithdrawals, "withdrawals")
	require.ErrorContains(t, noTransfers, "transfers")
}
