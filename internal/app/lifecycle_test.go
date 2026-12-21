package app

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func freeAddr(t *testing.T) string {
	t.Helper()
	listener, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := listener.Addr().String()
	require.NoError(t, listener.Close())
	return addr
}

func lifecycleConfig(t *testing.T) Config {
	t.Helper()
	t.Setenv("WALLET_ENV", "test")
	t.Setenv("WALLET_DB_URL", testkit.Postgres(t).AppURL)
	t.Setenv("WALLET_REDIS_URL", "redis://127.0.0.1:1/0")
	t.Setenv("WALLET_AUTH_SIGNING_KEYS", "k1:"+testSeed)
	t.Setenv("WALLET_AUTH_ACTIVE_KEY_ID", "k1")
	t.Setenv("WALLET_AUTH_PIN_KEYS", "p1:"+testSeed)
	t.Setenv("WALLET_AUTH_PIN_ACTIVE_KEY_ID", "p1")
	t.Setenv("WALLET_HTTP_ADDR", freeAddr(t))
	t.Setenv("WALLET_ADMIN_ADDR", freeAddr(t))
	cfg, err := LoadConfig()
	require.NoError(t, err)
	return cfg
}

// runUntilReady starts a process, waits for its readiness check, then stops it and returns its error.
func runUntilReady(t *testing.T, cfg Config, run func(context.Context, Config, Info) error) (string, error) {
	t.Helper()
	logs := &syncBuffer{}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- run(ctx, cfg, Info{Version: "test", Stdout: logs}) }()

	require.Eventually(t, func() bool {
		request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+cfg.Admin.Addr+"/readyz", nil)
		require.NoError(t, err)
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
		t.Fatal("did not stop after cancel")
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

func TestWork_RejectsMissingSettings(t *testing.T) {
	t.Parallel()
	require.ErrorContains(t, Work(t.Context(), Config{}, Info{}), "WALLET_DB_URL")
	require.ErrorContains(t, Work(t.Context(), Config{DB: DBConfig{URL: "postgres://x"}}, Info{}), "WALLET_WORKER_CONCURRENCY")
	broken := Config{DB: DBConfig{URL: "::not a url::"}, Worker: WorkerConfig{Concurrency: 1, SoftStopTimeout: time.Second}}
	require.ErrorContains(t, Work(t.Context(), broken, Info{Stdout: io.Discard}), "parse database URL")
}
