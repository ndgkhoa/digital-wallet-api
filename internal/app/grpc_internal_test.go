package app

import (
	"context"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry/logkey"
)

// addrLog hands over the address the server logs once it listens.
type addrLog struct{ addr chan string }

func (h addrLog) Enabled(context.Context, slog.Level) bool { return true }

func (h addrLog) Handle(_ context.Context, r slog.Record) error {
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == logkey.Addr {
			h.addr <- a.Value.String()
		}
		return true
	})
	return nil
}

func (h addrLog) WithAttrs([]slog.Attr) slog.Handler { return h }

func (h addrLog) WithGroup(string) slog.Handler { return h }

func TestServeGRPC_ReportsAnAddressInUse(t *testing.T) {
	t.Parallel()
	busy, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = busy.Close() })

	err = serveGRPC(t.Context(), slog.New(slog.DiscardHandler), busy.Addr().String(), grpc.NewServer(), time.Second)

	require.ErrorContains(t, err, "listen for grpc server")
}

func TestServeGRPC_StopsACallThatOutlivesTheTimeout(t *testing.T) {
	t.Parallel()
	logged := addrLog{addr: make(chan string, 1)}
	started := make(chan struct{})
	srv := grpc.NewServer(grpc.UnknownServiceHandler(func(_ any, stream grpc.ServerStream) error {
		close(started)
		<-stream.Context().Done()
		return stream.Context().Err()
	}))
	ctx, stop := context.WithCancel(t.Context())
	served := make(chan error, 1)
	go func() { served <- serveGRPC(ctx, slog.New(logged), "127.0.0.1:0", srv, 50*time.Millisecond) }()
	conn, err := grpc.NewClient(<-logged.addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	called := make(chan error, 1)
	go func() {
		called <- conn.Invoke(t.Context(), "/test.Slow/Wait", &emptypb.Empty{}, &emptypb.Empty{}, grpc.WaitForReady(true))
	}()
	<-started

	stop()

	require.NoError(t, <-served)
	require.Equal(t, codes.Unavailable, status.Code(<-called), "the forced stop cuts the call")
}

func TestConfig_RequireGRPC(t *testing.T) {
	t.Parallel()

	err := Config{}.requireGRPC()

	require.ErrorContains(t, err, "WALLET_GRPC_TLS_CERT")
}
