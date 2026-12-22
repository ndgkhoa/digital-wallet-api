package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"google.golang.org/grpc"

	"github.com/ndgkhoa/digital-wallet-api/internal/grpcapi"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry/logkey"
)

// GRPCConfig is the internal payment API; its client CA decides which services may call it.
type GRPCConfig struct {
	Addr         string `env:"ADDR" envDefault:":9090"`
	CertFile     string `env:"TLS_CERT"`
	KeyFile      string `env:"TLS_KEY"`
	ClientCAFile string `env:"CLIENT_CA"`
}

// requireGRPC checks what only serve needs; seed and the worker run no gRPC server.
func (c Config) requireGRPC() error {
	if c.GRPC.CertFile == "" || c.GRPC.KeyFile == "" || c.GRPC.ClientCAFile == "" {
		return errors.New("WALLET_GRPC_TLS_CERT, WALLET_GRPC_TLS_KEY and WALLET_GRPC_CLIENT_CA are required")
	}
	return nil
}

func newGRPCServer(cfg Config, db *postgres.DB, d *domain, registry prometheus.Registerer, logger *slog.Logger) (*grpc.Server, error) {
	tlsConfig, err := grpcapi.ServerTLS(cfg.GRPC.CertFile, cfg.GRPC.KeyFile, cfg.GRPC.ClientCAFile)
	if err != nil {
		return nil, err
	}
	merchants, err := identity.NewWallets(db)
	if err != nil {
		return nil, err
	}
	return grpcapi.NewServer(
		grpcapi.Config{TLS: tlsConfig, RequestTimeout: cfg.HTTP.RequestTimeout, Reflection: cfg.Env != "production"},
		grpcapi.Deps{Logger: logger, Registry: registry, Holds: d.holds, Webhooks: d.webhooks, Merchants: merchants},
	)
}

// serveGRPC stops gracefully when ctx ends, and hard after timeout so a stuck stream cannot hold shutdown.
func serveGRPC(ctx context.Context, logger *slog.Logger, addr string, srv *grpc.Server, timeout time.Duration) error {
	listener, err := new(net.ListenConfig).Listen(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("listen for grpc server on %s: %w", addr, err)
	}
	logger.InfoContext(ctx, "server started", slog.String(logkey.Server, "grpc"), slog.String(logkey.Addr, listener.Addr().String()))
	served := make(chan error, 1)
	go func() { served <- srv.Serve(listener) }()
	select {
	case err := <-served:
		return fmt.Errorf("grpc server: %w", err)
	case <-ctx.Done():
	}
	stopped := make(chan struct{})
	go func() {
		srv.GracefulStop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(timeout):
		srv.Stop()
	}
	if err := <-served; err != nil && !errors.Is(err, grpc.ErrServerStopped) {
		return fmt.Errorf("grpc server: %w", err)
	}
	return nil
}
