package grpcapi

import (
	"context"
	"errors"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/ndgkhoa/digital-wallet-api/internal/hold"
	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/webhook"
)

// errorDomain names us in ErrorInfo, so callers can tell us from a proxy.
const errorDomain = "digital-wallet-api"

// errorMapping is one row from a domain error to docs/error-codes.md, gRPC column.
type errorMapping struct {
	err    error
	code   codes.Code
	reason string
}

var domainErrors = []errorMapping{
	{hold.ErrHoldNotFound, codes.NotFound, "not_found"},
	{hold.ErrInvalidState, codes.FailedPrecondition, "invalid_state"},
	{hold.ErrCaptureExceedsHold, codes.FailedPrecondition, "capture_exceeds_hold"},
	{hold.ErrRefundExceedsCapture, codes.FailedPrecondition, "refund_exceeds_capture"},
	{hold.ErrAmountOutOfRange, codes.InvalidArgument, "amount_out_of_range"},
	{money.ErrOverflow, codes.InvalidArgument, "amount_out_of_range"},
	{money.ErrUnsupportedCurrency, codes.InvalidArgument, "currency_not_supported"},
	{money.ErrInvalidAmount, codes.InvalidArgument, "validation_failed"},
	{idempotency.ErrInvalidKey, codes.InvalidArgument, "validation_failed"},
	{hold.ErrInvalidDescription, codes.InvalidArgument, "validation_failed"},
	{hold.ErrExpiryOutOfRange, codes.InvalidArgument, "validation_failed"},
	{idempotency.ErrInProgress, codes.Aborted, "idempotency_key_in_progress"},
	{idempotency.ErrReused, codes.FailedPrecondition, "idempotency_key_reused"},
	{idempotency.ErrLeaseLost, codes.Unavailable, "service_unavailable"},
	{webhook.ErrEndpointNotFound, codes.NotFound, "not_found"},
	{webhook.ErrDeliveryNotFound, codes.NotFound, "not_found"},
	{webhook.ErrInvalidURL, codes.InvalidArgument, "validation_failed"},
	{webhook.ErrTooManyEndpoints, codes.FailedPrecondition, "webhook_endpoint_limit"},
	{errInvalidPageToken, codes.InvalidArgument, "validation_failed"},
}

// domainStatus maps a domain error to its status; anything else is internal.
func domainStatus(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	resp, err := handler(ctx, req)
	if err == nil {
		return resp, nil
	}
	if _, ok := status.FromError(err); ok {
		return resp, err
	}
	for _, m := range domainErrors {
		if errors.Is(err, m.err) {
			return nil, statusError(m.code, m.reason, m.err.Error())
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, statusError(codes.Unavailable, "service_unavailable", "the call ran out of time; retry with the same key")
	}
	return nil, internalError(ctx, err)
}

// internalError keeps the cause for the log and tells the caller nothing.
func internalError(ctx context.Context, err error) error {
	if c, ok := ctx.Value(callKey{}).(*call); ok {
		c.cause = err
	}
	return statusError(codes.Internal, "internal_error", "internal error")
}

// statusError puts the error code in ErrorInfo, as Google's API guide does.
func statusError(code codes.Code, reason, message string) error {
	st, err := status.New(code, message).WithDetails(&errdetails.ErrorInfo{Reason: reason, Domain: errorDomain})
	if err != nil {
		return status.Error(code, message)
	}
	return st.Err()
}
