package grpcapi_test

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/grpcapi"
	walletv1 "github.com/ndgkhoa/digital-wallet-api/internal/grpcapi/gen/wallet/v1"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/certs"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
)

// unreachable stands in for a merchant lookup whose database is down.
type unreachable struct{}

func (unreachable) Merchant(context.Context, string) (identity.Merchant, error) {
	return identity.Merchant{}, errors.New("merchants table is unreachable")
}

// panics stands in for a merchant lookup with a bug.
type panics struct{}

func (panics) Merchant(context.Context, string) (identity.Merchant, error) { panic("lookup bug") }

func TestPaymentService_TurnsAPanicIntoAnInternalError(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	srv := startServer(t, f.holds, f.webhooks, panics{})
	f.ca, f.addr = srv.ca, srv.addr

	_, err := f.client(t, shopID).GetPayment(t.Context(), &walletv1.GetPaymentRequest{PaymentId: key()})

	requireStatus(t, err, "Internal", "internal_error")
	require.Contains(t, srv.logs.String(), "lookup bug", "the panic is logged, not sent")
	require.NotContains(t, err.Error(), "lookup bug")
}

func TestPaymentService_HidesAFailedMerchantLookup(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	srv := startServer(t, f.holds, f.webhooks, unreachable{})
	f.ca, f.addr = srv.ca, srv.addr

	_, err := f.client(t, shopID).GetPayment(t.Context(), &walletv1.GetPaymentRequest{PaymentId: key()})

	requireStatus(t, err, "Internal", "internal_error")
	require.Contains(t, srv.logs.String(), "merchants table is unreachable")
	require.NoError(t, testutil.GatherAndCompare(srv.registry, strings.NewReader(`
# HELP wallet_grpc_requests_total gRPC calls answered, by method and status code.
# TYPE wallet_grpc_requests_total counter
wallet_grpc_requests_total{code="Internal",method="/wallet.v1.PaymentService/GetPayment"} 1
`), "wallet_grpc_requests_total"))
}

func TestPaymentService_KeepsTheCallersDeadline(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.merchant(t, "0902000001", shopID)
	ctx, cancel := context.WithTimeout(t.Context(), time.Nanosecond)
	defer cancel()

	_, err := f.client(t, shopID).GetPayment(ctx, &walletv1.GetPaymentRequest{PaymentId: key()})

	require.ErrorContains(t, err, "DeadlineExceeded")
}

func TestServerTLS_RefusesBadFiles(t *testing.T) {
	t.Parallel()
	ca, err := certs.NewAuthority("test CA", clock.System{}.Now(), time.Hour)
	require.NoError(t, err)
	server, err := ca.Server([]string{"localhost"}, clock.System{}.Now(), time.Hour)
	require.NoError(t, err)
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, data, 0o600))
		return path
	}
	cert, key, garbage := write("server.pem", server.Cert), write("server-key.pem", server.Key), write("garbage.pem", []byte("not a certificate"))
	tests := []struct {
		name          string
		cert, key, ca string
		wantErr       string
	}{
		{name: "no server key", cert: cert, key: filepath.Join(dir, "missing.pem"), ca: garbage, wantErr: "load gRPC server certificate"},
		{name: "no client CA file", cert: cert, key: key, ca: filepath.Join(dir, "missing.pem"), wantErr: "read gRPC client CA"},
		{name: "client CA without a certificate", cert: cert, key: key, ca: garbage, wantErr: "holds no PEM certificate"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := grpcapi.ServerTLS(tt.cert, tt.key, tt.ca)

			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestNewServer_Rejects(t *testing.T) {
	t.Parallel()

	_, noTLS := grpcapi.NewServer(grpcapi.Config{}, grpcapi.Deps{})

	require.ErrorContains(t, noTLS, "needs TLS")
}

func TestNewServer_RefusesMetricsAlreadyRegistered(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	registry := prometheus.NewRegistry()
	cfg := grpcapi.Config{TLS: &tls.Config{MinVersion: tls.VersionTLS13}, RequestTimeout: time.Second}
	deps := grpcapi.Deps{Logger: slog.New(slog.DiscardHandler), Registry: registry, Holds: f.holds, Webhooks: f.webhooks, Merchants: unreachable{}}
	_, err := grpcapi.NewServer(cfg, deps)
	require.NoError(t, err)

	_, again := grpcapi.NewServer(cfg, deps)

	require.ErrorContains(t, again, "register gRPC metrics")
}
