package app

import (
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
)

func TestServeGRPC_ReportsAnAddressInUse(t *testing.T) {
	t.Parallel()
	busy, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = busy.Close() })

	err = serveGRPC(t.Context(), slog.New(slog.DiscardHandler), busy.Addr().String(), grpc.NewServer(), time.Second)

	require.ErrorContains(t, err, "listen for grpc server")
}

func TestConfig_RequireGRPC(t *testing.T) {
	t.Parallel()

	err := Config{}.requireGRPC()

	require.ErrorContains(t, err, "WALLET_GRPC_TLS_CERT")
}
