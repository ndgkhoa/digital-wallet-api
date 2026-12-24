package app

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/certs"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

func freeAddr(tb testing.TB) string {
	tb.Helper()
	listener, err := new(net.ListenConfig).Listen(tb.Context(), "tcp", "127.0.0.1:0")
	require.NoError(tb, err)
	addr := listener.Addr().String()
	require.NoError(tb, listener.Close())
	return addr
}

func lifecycleConfig(tb testing.TB) Config {
	tb.Helper()
	tb.Setenv("WALLET_ENV", "test")
	tb.Setenv("WALLET_DB_URL", testkit.Postgres(tb).AppURL)
	tb.Setenv("WALLET_REDIS_URL", "redis://127.0.0.1:1/0")
	tb.Setenv("WALLET_BANK_URL", "http://127.0.0.1:1")
	tb.Setenv("WALLET_BANK_CALLBACK_SECRET", "bank-callback-secret-0123456789ab")
	tb.Setenv("WALLET_BANK_ACCOUNT_KEYS", "a1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	tb.Setenv("WALLET_BANK_ACCOUNT_ACTIVE_KEY_ID", "a1")
	tb.Setenv("WALLET_BANK_ACCOUNT_LOOKUP_KEY", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	tb.Setenv("WALLET_WEBHOOK_SECRET_KEYS", "w1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	tb.Setenv("WALLET_WEBHOOK_SECRET_ACTIVE_KEY_ID", "w1")
	tb.Setenv("WALLET_AUTH_SIGNING_KEYS", "k1:"+testSeed)
	tb.Setenv("WALLET_AUTH_ACTIVE_KEY_ID", "k1")
	tb.Setenv("WALLET_AUTH_PIN_KEYS", "p1:"+testSeed)
	tb.Setenv("WALLET_AUTH_PIN_ACTIVE_KEY_ID", "p1")
	setGRPCCerts(tb)
	tb.Setenv("WALLET_HTTP_ADDR", freeAddr(tb))
	tb.Setenv("WALLET_ADMIN_ADDR", freeAddr(tb))
	cfg, err := LoadConfig()
	require.NoError(tb, err)
	return cfg
}

// runUntilReady starts a process, reads its metrics once ready, stops it, returns its error.
func runUntilReady(tb testing.TB, cfg Config, run func(context.Context, Config, Info) error) (logs, metrics string, err error) {
	tb.Helper()
	out := &testkit.SyncBuffer{}
	ctx, cancel := context.WithCancel(tb.Context())
	done := make(chan error, 1)
	go func() { done <- run(ctx, cfg, Info{Version: "test", Stdout: out}) }()

	require.Eventually(tb, func() bool {
		request, err := http.NewRequestWithContext(tb.Context(), http.MethodGet, "http://"+cfg.Admin.Addr+"/readyz", nil)
		require.NoError(tb, err)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			return false
		}
		_ = response.Body.Close()
		return response.StatusCode == http.StatusOK
	}, 10*time.Second, 50*time.Millisecond, "never ready: %s", out.String())
	metrics = get(tb, "http://"+cfg.Admin.Addr+"/metrics")

	cancel()
	select {
	case err := <-done:
		return out.String(), metrics, err
	case <-time.After(30 * time.Second):
		tb.Fatal("did not stop after cancel")
		return "", "", nil
	}
}

func get(tb testing.TB, url string) string {
	tb.Helper()
	request, err := http.NewRequestWithContext(tb.Context(), http.MethodGet, url, nil)
	require.NoError(tb, err)
	response, err := http.DefaultClient.Do(request)
	require.NoError(tb, err)
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	require.NoError(tb, err)
	return string(body)
}

func TestServe_IsReadyThenStopsCleanly(t *testing.T) {
	logs, _, err := runUntilReady(t, lifecycleConfig(t), Serve)

	require.NoError(t, err)
	require.Contains(t, logs, `"msg":"servers stopped"`)
}

func TestWork_IsReadyThenStopsCleanly(t *testing.T) {
	logs, metrics, err := runUntilReady(t, lifecycleConfig(t), Work)

	require.NoError(t, err)
	require.Contains(t, logs, `"msg":"jobs stopped"`)
	for _, name := range []string{"wallet_webhook_delivery_delay_seconds_count", "wallet_funding_withdrawal_report_delay_seconds_count", "wallet_reconcile_days_total"} {
		require.Contains(t, metrics, name, "the objectives' indicators come from the worker")
	}
}

func TestWork_RefusesAccountKeysItCannotUse(t *testing.T) {
	cfg := lifecycleConfig(t)
	cfg.Bank.AccountActiveKeyID = "missing"

	err := Work(t.Context(), cfg, Info{Stdout: io.Discard})

	require.ErrorContains(t, err, "WALLET_BANK_ACCOUNT_KEYS")
}

func TestWork_RejectsMissingSettings(t *testing.T) {
	t.Parallel()
	require.ErrorContains(t, Work(t.Context(), Config{}, Info{}), "WALLET_DB_URL")
	require.ErrorContains(t, Work(t.Context(), Config{DB: DBConfig{URL: "postgres://x"}}, Info{}), "WALLET_BANK_URL")
	bank := BankConfig{URL: "http://127.0.0.1:1"}
	require.ErrorContains(t, Work(t.Context(), Config{DB: DBConfig{URL: "postgres://x"}, Bank: bank}, Info{}), "WALLET_WORKER_CONCURRENCY")
	broken := Config{DB: DBConfig{URL: "::not a url::"}, Bank: bank, Worker: WorkerConfig{Concurrency: 1, SoftStopTimeout: time.Second}}
	require.ErrorContains(t, Work(t.Context(), broken, Info{Stdout: io.Discard}), "parse database URL")
}

// setGRPCCerts writes a CA and server certificate, as `wallet certs` does.
func setGRPCCerts(tb testing.TB) {
	tb.Helper()
	dir := tb.TempDir()
	files, err := certs.NewAuthority("test CA", clock.System{}.Now(), time.Hour)
	require.NoError(tb, err)
	server, err := files.Server([]string{"localhost"}, clock.System{}.Now(), time.Hour)
	require.NoError(tb, err)
	pemFiles := map[string][]byte{"ca.pem": files.PEM, "server.pem": server.Cert, "server-key.pem": server.Key}
	for name, data := range pemFiles {
		require.NoError(tb, os.WriteFile(filepath.Join(dir, name), data, 0o600))
	}
	tb.Setenv("WALLET_GRPC_ADDR", freeAddr(tb))
	tb.Setenv("WALLET_GRPC_TLS_CERT", filepath.Join(dir, "server.pem"))
	tb.Setenv("WALLET_GRPC_TLS_KEY", filepath.Join(dir, "server-key.pem"))
	tb.Setenv("WALLET_GRPC_CLIENT_CA", filepath.Join(dir, "ca.pem"))
}
