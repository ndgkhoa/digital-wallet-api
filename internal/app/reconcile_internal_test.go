package app

import (
	"bytes"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/banksim"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/reconcile"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

// reconcileConfig points the worker settings at a fresh database and a simulated bank.
func reconcileConfig(t *testing.T) Config {
	t.Helper()
	database := testkit.Postgres(t)
	location, err := time.LoadLocation("Asia/Ho_Chi_Minh")
	require.NoError(t, err)
	sim := banksim.NewServer(banksim.New(clock.System{}, location), banksim.Config{CallbackURL: "http://127.0.0.1:1", Secret: []byte("s")}, clock.System{}, slog.New(slog.DiscardHandler))
	bankServer := httptest.NewServer(sim.Handler())
	t.Cleanup(func() { bankServer.Close(); sim.Close() })
	t.Setenv("WALLET_ENV", "test")
	t.Setenv("WALLET_DB_URL", database.AppURL)
	t.Setenv("WALLET_BANK_URL", bankServer.URL)
	t.Setenv("WALLET_BANK_ACCOUNT_KEYS", "a1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	t.Setenv("WALLET_BANK_ACCOUNT_ACTIVE_KEY_ID", "a1")
	t.Setenv("WALLET_BANK_ACCOUNT_LOOKUP_KEY", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	t.Setenv("WALLET_WEBHOOK_SECRET_KEYS", "w1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	t.Setenv("WALLET_WEBHOOK_SECRET_ACTIVE_KEY_ID", "w1")
	cfg, err := LoadConfig()
	require.NoError(t, err)
	return cfg
}

func TestReconcile_FromTheBankOrAnOperatorsFile(t *testing.T) {
	cfg := reconcileConfig(t)
	var logs bytes.Buffer

	fromBank := Reconcile(t.Context(), cfg, Info{Stdout: &logs}, ReconcileOptions{Date: "2026-12-01"})
	uploaded := Reconcile(t.Context(), cfg, Info{Stdout: &logs}, ReconcileOptions{
		Date: "2026-12-02", File: []byte(reconcile.Header + "\n2026-12-02,DP01,deposit,DEP-ABCDEFGHIJ,250000,VND\n"),
	})

	require.NoError(t, fromBank)
	require.NoError(t, uploaded)
	require.Contains(t, logs.String(), `"business_date":"2026-12-01","matched":0,"breaks":0,"opened":0`)
	require.Contains(t, logs.String(), `"business_date":"2026-12-02","matched":0,"breaks":1,"opened":1`)
}

func TestReconcile_Refuses(t *testing.T) {
	cfg := reconcileConfig(t)
	tests := []struct {
		name    string
		opts    ReconcileOptions
		wantErr error
	}{
		{name: "a date written otherwise", opts: ReconcileOptions{Date: "01/12/2026"}, wantErr: reconcile.ErrInvalidFile},
		{name: "a malformed file", opts: ReconcileOptions{Date: "2026-12-01", File: []byte("nonsense")}, wantErr: reconcile.ErrInvalidFile},
		{name: "a day that has not ended", opts: ReconcileOptions{Date: "2999-01-01"}, wantErr: reconcile.ErrDateNotFinished},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Reconcile(t.Context(), cfg, Info{Stdout: &bytes.Buffer{}}, tt.opts)

			require.ErrorIs(t, err, tt.wantErr)
		})
	}
	require.ErrorContains(t, Reconcile(t.Context(), Config{}, Info{}, ReconcileOptions{Date: "2026-12-01"}), "WALLET_DB_URL")
}
