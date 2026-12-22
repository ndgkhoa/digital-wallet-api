package grpcapi

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"buf.build/go/protovalidate"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry/logkey"
)

type (
	merchantKey struct{}
	callKey     struct{}
)

// call collects what inner interceptors learn, for the one log line the outer one writes.
type call struct {
	clientService string
	// cause is the error behind an internal status: logged here, never sent to the caller.
	cause error
}

// callLog writes one `grpc call` line per call, as docs/logging-conventions.md says.
func callLog(logger *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		start := time.Now()
		c := &call{}
		resp, err := handler(context.WithValue(ctx, callKey{}, c), req)
		code := status.Code(err)
		attrs := []slog.Attr{
			slog.String(logkey.RPCMethod, info.FullMethod),
			slog.String(logkey.RPCStatus, code.String()),
			slog.Int64(logkey.DurationMS, time.Since(start).Milliseconds()),
		}
		if c.clientService != "" {
			attrs = append(attrs, slog.String(logkey.ClientService, c.clientService))
		}
		level := slog.LevelInfo
		if code == codes.Internal || code == codes.Unknown {
			level = slog.LevelError
			cause := err
			if c.cause != nil {
				cause = c.cause
			}
			attrs = append(attrs, slog.String(logkey.Error, cause.Error()))
		}
		logger.LogAttrs(ctx, level, "grpc call", attrs...)
		return resp, err
	}
}

// authenticate maps the verified client certificate to a merchant; health and reflection need only the certificate.
func authenticate(merchants MerchantFinder) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if strings.HasPrefix(info.FullMethod, "/grpc.health.") || strings.HasPrefix(info.FullMethod, "/grpc.reflection.") {
			return handler(ctx, req)
		}
		id, ok := clientIdentity(ctx)
		if !ok {
			return nil, statusError(codes.Unauthenticated, "unauthenticated", "a client certificate is required")
		}
		if c, ok := ctx.Value(callKey{}).(*call); ok {
			c.clientService = id
		}
		m, err := merchants.Merchant(ctx, id)
		if errors.Is(err, identity.ErrMerchantNotFound) {
			return nil, statusError(codes.Unauthenticated, "unauthenticated", "the client certificate names no active merchant")
		}
		if err != nil {
			return nil, err
		}
		return handler(context.WithValue(ctx, merchantKey{}, m), req)
	}
}

// clientIdentity prefers the URI SAN, as SPIFFE names workloads, then the common name.
func clientIdentity(ctx context.Context) (string, bool) {
	p, ok := peer.FromContext(ctx)
	if !ok {
		return "", false
	}
	tlsInfo, ok := p.AuthInfo.(credentials.TLSInfo)
	if !ok || len(tlsInfo.State.VerifiedChains) == 0 || len(tlsInfo.State.VerifiedChains[0]) == 0 {
		return "", false
	}
	leaf := tlsInfo.State.VerifiedChains[0][0]
	if len(leaf.URIs) > 0 {
		return leaf.URIs[0].String(), true
	}
	return leaf.Subject.CommonName, leaf.Subject.CommonName != ""
}

func merchantFrom(ctx context.Context) (identity.Merchant, error) {
	m, ok := ctx.Value(merchantKey{}).(identity.Merchant)
	if !ok {
		return identity.Merchant{}, errors.New("call has no merchant; the auth interceptor did not run")
	}
	return m, nil
}

// validate checks the protovalidate rules of the request before any handler runs.
func validate(v protovalidate.Validator) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if msg, ok := req.(proto.Message); ok {
			if err := v.Validate(msg); err != nil {
				return nil, statusError(codes.InvalidArgument, "validation_failed", err.Error())
			}
		}
		return handler(ctx, req)
	}
}
