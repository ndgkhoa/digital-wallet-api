package grpcapi

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	walletv1 "github.com/ndgkhoa/digital-wallet-api/internal/grpcapi/gen/wallet/v1"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
)

// Handlers are called here without the validation interceptor, to show they never panic on a bad ID.
func TestWebhookHandlers_RefuseABadIDWithoutTheValidator(t *testing.T) {
	t.Parallel()
	ctx := context.WithValue(t.Context(), merchantKey{}, identity.Merchant{})
	w := &webhooks{}

	_, disable := w.DisableWebhookEndpoint(ctx, &walletv1.DisableWebhookEndpointRequest{EndpointId: "not-a-uuid"})
	_, redeliver := w.RedeliverWebhook(ctx, &walletv1.RedeliverWebhookRequest{DeliveryId: "not-a-uuid"})

	require.Equal(t, codes.InvalidArgument, status.Code(disable))
	require.Equal(t, codes.InvalidArgument, status.Code(redeliver))
}
