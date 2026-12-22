package app

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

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
	tb.Setenv("WALLET_AUTH_SIGNING_KEYS", "k1:"+testSeed)
	tb.Setenv("WALLET_AUTH_ACTIVE_KEY_ID", "k1")
	tb.Setenv("WALLET_AUTH_PIN_KEYS", "p1:"+testSeed)
	tb.Setenv("WALLET_AUTH_PIN_ACTIVE_KEY_ID", "p1")
	tb.Setenv("WALLET_HTTP_ADDR", freeAddr(tb))
	tb.Setenv("WALLET_ADMIN_ADDR", freeAddr(tb))
	cfg, err := LoadConfig()
	require.NoError(tb, err)
	return cfg
}

// runUntilReady starts a process, waits for its readiness check, then stops it and returns its error.
func runUntilReady(tb testing.TB, cfg Config, run func(context.Context, Config, Info) error) (string, error) {
	tb.Helper()
	logs := &testkit.SyncBuffer{}
	ctx, cancel := context.WithCancel(tb.Context())
	done := make(chan error, 1)
	go func() { done <- run(ctx, cfg, Info{Version: "test", Stdout: logs}) }()

	require.Eventually(tb, func() bool {
		request, err := http.NewRequestWithContext(tb.Context(), http.MethodGet, "http://"+cfg.Admin.Addr+"/readyz", nil)
		require.NoError(tb, err)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			return false
		}
		_ = response.Body.Close()
		return response.StatusCode == http.StatusOK
	}, 10*time.Second, 50*time.Millisecond, "never ready: %s", logs.String())

	cancel()
	select {
	case err := <-done:
		return logs.String(), err
	case <-time.After(30 * time.Second):
		tb.Fatal("did not stop after cancel")
		return "", nil
	}
}

func TestServe_IsReadyThenStopsCleanly(t *testing.T) {
	logs, err := runUntilReady(t, lifecycleConfig(t), Serve)

	require.NoError(t, err)
	require.Contains(t, logs, `"msg":"servers stopped"`)
}

func TestWork_IsReadyThenStopsCleanly(t *testing.T) {
	logs, err := runUntilReady(t, lifecycleConfig(t), Work)

	require.NoError(t, err)
	require.Contains(t, logs, `"msg":"jobs stopped"`)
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
