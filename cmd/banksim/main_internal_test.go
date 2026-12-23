package main

import (
	"context"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func setRequired(tb testing.TB) {
	tb.Helper()
	tb.Setenv("BANKSIM_CALLBACK_URL", "http://127.0.0.1:1/v1/bank/callbacks")
	tb.Setenv("BANKSIM_CALLBACK_SECRET", "bank-callback-secret-0123456789ab")
}

func TestRun_RefusesBadSettings(t *testing.T) {
	tests := []struct {
		name    string
		set     func(t *testing.T)
		wantErr string
	}{
		{name: "no callback URL", set: func(t *testing.T) {
			t.Helper()
			setRequired(t)
			require.NoError(t, os.Unsetenv("BANKSIM_CALLBACK_URL"))
		}, wantErr: "BANKSIM_CALLBACK_URL"},
		{name: "unknown time zone", set: func(t *testing.T) {
			t.Helper()
			setRequired(t)
			t.Setenv("BANKSIM_TIMEZONE", "Mars/Olympus")
		}, wantErr: "Mars/Olympus"},
		{name: "address in use", set: func(t *testing.T) {
			t.Helper()
			setRequired(t)
			busy, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
			require.NoError(t, err)
			t.Cleanup(func() { _ = busy.Close() })
			t.Setenv("BANKSIM_ADDR", busy.Addr().String())
		}, wantErr: "address already in use"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.set(t)

			err := run(t.Context())

			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestRun_ServesUntilCancelled(t *testing.T) {
	setRequired(t)
	free, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := free.Addr().String()
	require.NoError(t, free.Close())
	t.Setenv("BANKSIM_ADDR", addr)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)

	go func() { done <- run(ctx) }()
	require.Eventually(t, func() bool {
		request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+"/v1/transactions/DP1", nil)
		require.NoError(t, err)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			return false
		}
		_ = response.Body.Close()
		return response.StatusCode == http.StatusNotFound
	}, 5*time.Second, 20*time.Millisecond)
	cancel()

	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(15 * time.Second):
		t.Fatal("run did not stop after the context ended")
	}
}
