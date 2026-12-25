package grpcapi

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestDomainStatus_DeadlineExceededIsRetryable(t *testing.T) {
	t.Parallel()
	handler := func(context.Context, any) (any, error) {
		return nil, fmt.Errorf("post entry: %w", context.DeadlineExceeded)
	}

	_, err := domainStatus(t.Context(), nil, &grpc.UnaryServerInfo{}, handler)

	st, ok := status.FromError(err)
	require.True(t, ok)
	require.Equal(t, codes.Unavailable, st.Code())
	require.Len(t, st.Details(), 1)
	info, ok := st.Details()[0].(*errdetails.ErrorInfo)
	require.True(t, ok)
	require.Equal(t, reasonServiceUnavailable, info.GetReason())
}
