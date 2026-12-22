// Package grpcapi is the internal gRPC adapter for api/proto; merchants call it with client certificates.
package grpcapi

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/ndgkhoa/digital-wallet-api/internal/webhook"

	"github.com/prometheus/client_golang/prometheus"

	"buf.build/go/protovalidate"
	"github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/recovery"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"

	walletv1 "github.com/ndgkhoa/digital-wallet-api/internal/grpcapi/gen/wallet/v1"
	"github.com/ndgkhoa/digital-wallet-api/internal/hold"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry/logkey"
)

type Config struct {
	TLS            *tls.Config
	RequestTimeout time.Duration
	// Reflection lists the services to tools such as grpcurl; it stays off in production.
	Reflection bool
}

// MerchantFinder names the merchant a verified client certificate belongs to.
type MerchantFinder interface {
	Merchant(ctx context.Context, clientIdentity string) (identity.Merchant, error)
}

type Deps struct {
	Logger    *slog.Logger
	Registry  prometheus.Registerer
	Holds     *hold.Service
	Webhooks  *webhook.Service
	Merchants MerchantFinder
}

func NewServer(cfg Config, deps Deps) (*grpc.Server, error) {
	if cfg.TLS == nil || cfg.RequestTimeout <= 0 {
		return nil, errors.New("gRPC server needs TLS and a request timeout")
	}
	if deps.Logger == nil || deps.Registry == nil || deps.Holds == nil || deps.Webhooks == nil || deps.Merchants == nil {
		return nil, errors.New("gRPC server needs a logger, a metrics registry, the hold and webhook services and merchants")
	}
	m, err := newMetrics(deps.Registry)
	if err != nil {
		return nil, err
	}
	validator, err := protovalidate.New()
	if err != nil {
		return nil, fmt.Errorf("build the request validator: %w", err)
	}
	srv := grpc.NewServer(
		grpc.Creds(credentials.NewTLS(cfg.TLS)),
		grpc.StatsHandler(otelgrpc.NewServerHandler()),
		// The call log is outermost, so it records the status every other interceptor settled on.
		grpc.ChainUnaryInterceptor(
			callLog(deps.Logger, m),
			recovery.UnaryServerInterceptor(recovery.WithRecoveryHandlerContext(recovered(deps.Logger))),
			deadline(cfg.RequestTimeout),
			authenticate(deps.Merchants),
			validate(validator),
			domainStatus,
		),
	)
	walletv1.RegisterPaymentServiceServer(srv, &payments{holds: deps.Holds})
	walletv1.RegisterWebhookServiceServer(srv, &webhooks{webhooks: deps.Webhooks})
	healthpb.RegisterHealthServer(srv, health.NewServer())
	if cfg.Reflection {
		reflection.Register(srv)
	}
	return srv, nil
}

// ServerTLS requires a client certificate signed by clientCA from every caller, over TLS 1.3 only.
func ServerTLS(certFile, keyFile, clientCAFile string) (*tls.Config, error) {
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("load gRPC server certificate: %w", err)
	}
	pem, err := os.ReadFile(filepath.Clean(clientCAFile))
	if err != nil {
		return nil, fmt.Errorf("read gRPC client CA: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, errors.New("gRPC client CA holds no PEM certificate")
	}
	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		ClientCAs:    pool,
		ClientAuth:   tls.RequireAndVerifyClientCert,
		MinVersion:   tls.VersionTLS13,
	}, nil
}

// deadline gives a call without one the same budget as an HTTP request.
func deadline(timeout time.Duration) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if _, ok := ctx.Deadline(); ok {
			return handler(ctx, req)
		}
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		return handler(ctx, req)
	}
}

// recovered turns a panic into a plain internal error; the stack goes to the log, never to the caller.
func recovered(logger *slog.Logger) recovery.RecoveryHandlerFuncContext {
	return func(ctx context.Context, p any) error {
		logger.ErrorContext(ctx, "panic in gRPC handler", slog.String(logkey.Error, fmt.Sprint(p)))
		return statusError(codes.Internal, "internal_error", "internal error")
	}
}
