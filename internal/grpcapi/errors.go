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
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/limits"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
)

// errorDomain names us in ErrorInfo, so a caller can tell our codes from a proxy's.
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
	{hold.ErrWalletFrozen, codes.FailedPrecondition, "wallet_frozen"},
	{identity.ErrWalletNotFound, codes.FailedPrecondition, "wallet_not_found"},
	{ledger.ErrInsufficientFunds, codes.FailedPrecondition, "insufficient_funds"},
	{limits.ErrExceeded, codes.FailedPrecondition, "limit_exceeded"},
	{hold.ErrAmountOutOfRange, codes.InvalidArgument, "amount_out_of_range"},
	{money.ErrOverflow, codes.InvalidArgument, "amount_out_of_range"},
	{money.ErrUnsupportedCurrency, codes.InvalidArgument, "currency_not_supported"},
	{money.ErrInvalidAmount, codes.InvalidArgument, "validation_failed"},
	{hold.ErrIdempotencyKey, codes.InvalidArgument, "validation_failed"},
	{hold.ErrDescriptionTooLong, codes.InvalidArgument, "validation_failed"},
	{hold.ErrExpiryOutOfRange, codes.InvalidArgument, "validation_failed"},
	{idempotency.ErrInProgress, codes.Aborted, "idempotency_key_in_progress"},
	{idempotency.ErrReused, codes.FailedPrecondition, "idempotency_key_reused"},
	{idempotency.ErrLeaseLost, codes.Unavailable, "service_unavailable"},
}

// domainStatus turns a domain error into its status; anything unknown is internal and says nothing more.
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

// internalError keeps the cause for the call's log line and tells the caller nothing more.
func internalError(ctx context.Context, err error) error {
	if c, ok := ctx.Value(callKey{}).(*call); ok {
		c.cause = err
	}
	return statusError(codes.Internal, "internal_error", "internal error")
}

// statusError carries the code of docs/error-codes.md in an ErrorInfo detail, as Google's API design guide does.
func statusError(code codes.Code, reason, message string) error {
	st, err := status.New(code, message).WithDetails(&errdetails.ErrorInfo{Reason: reason, Domain: errorDomain})
	if err != nil {
		return status.Error(code, message)
	}
	return st.Err()
}
