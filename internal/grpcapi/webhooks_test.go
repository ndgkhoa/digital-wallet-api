package grpcapi_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/google/uuid"
	standardwebhooks "github.com/standard-webhooks/standard-webhooks/libraries/go"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	walletv1 "github.com/ndgkhoa/digital-wallet-api/internal/grpcapi/gen/wallet/v1"
	"github.com/ndgkhoa/digital-wallet-api/internal/sample"
)

const otherShop = "spiffe://wallet/merchant/other"

func (f fixture) webhookClient(tb testing.TB, id string) walletv1.WebhookServiceClient {
	tb.Helper()
	return walletv1.NewWebhookServiceClient(f.conn(tb, id))
}

// paid creates, approves and captures a payment, so the merchant has two events.
func (f fixture) paid(tb testing.TB) string {
	tb.Helper()
	customer := f.customer(tb, "0901000001", 1_000_000)
	created, err := f.client(tb, shopID).CreatePayment(tb.Context(), &walletv1.CreatePaymentRequest{IdempotencyKey: key(), Amount: vnd(300_000), Description: sample.Get().TestData.PaymentDescription})
	require.NoError(tb, err)
	f.approve(tb, customer, created.GetPayment().GetId())
	_, err = f.client(tb, shopID).CapturePayment(tb.Context(), &walletv1.CapturePaymentRequest{
		IdempotencyKey: key(), PaymentId: created.GetPayment().GetId(), Amount: vnd(100_000),
	})
	require.NoError(tb, err)
	return created.GetPayment().GetId()
}

func (f fixture) deliveries(tb testing.TB) []*walletv1.WebhookDelivery {
	tb.Helper()
	page, err := f.webhookClient(tb, shopID).ListWebhookDeliveries(tb.Context(), &walletv1.ListWebhookDeliveriesRequest{})
	require.NoError(tb, err)
	return page.GetDeliveries()
}

func TestWebhookService_DeliversSignedPaymentEvents(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.merchant(t, "0902000001", shopID)
	created, err := f.webhookClient(t, shopID).CreateWebhookEndpoint(t.Context(), &walletv1.CreateWebhookEndpointRequest{Url: f.receiver.url + "/hooks"})
	require.NoError(t, err)
	paymentID := f.paid(t)

	queued := f.deliveries(t)
	for _, d := range queued {
		require.NoError(t, f.webhooks.Deliver(t.Context(), uuid.MustParse(d.GetId())))
	}

	require.Regexp(t, `^whsec_`, created.GetSecret())
	require.Len(t, queued, 2)
	require.Equal(t, "payment.captured", queued[0].GetEventType(), "newest first")
	require.Equal(t, "payment.authorized", queued[1].GetEventType())
	verifier, err := standardwebhooks.NewWebhook(created.GetSecret())
	require.NoError(t, err)
	got := f.receiver.received()
	require.Len(t, got, 2)
	for _, r := range got {
		require.NoError(t, verifier.VerifyIgnoringTimestamp(r.body, r.header), "a Standard Webhooks library accepts the signature")
		require.Equal(t, strconv.FormatInt(start.Unix(), 10), r.header.Get("webhook-timestamp"), "the test clock signs it")
	}
	require.Equal(t, queued[0].GetId(), got[0].header.Get("webhook-id"), "the webhook-id is the delivery's ID")
	var captured map[string]any
	require.NoError(t, json.Unmarshal(got[0].body, &captured))
	require.Equal(t, "payment.captured", captured["type"])
	data := captured["data"].(map[string]any)
	require.Equal(t, paymentID, data["payment_id"])
	require.Equal(t, "100000", data["moved"])
	require.Equal(t, "100000", data["captured"])
	after := f.deliveries(t)
	require.Equal(t, walletv1.WebhookDeliveryStatus_WEBHOOK_DELIVERY_STATUS_SUCCEEDED, after[0].GetStatus())
	require.Equal(t, int32(1), after[0].GetAttempts())
	require.Equal(t, int32(http.StatusNoContent), after[0].GetLastStatusCode())
	require.NotNil(t, after[0].GetDeliveredAt())
}

func TestWebhookService_RetriesThenRedeliversAFailedDelivery(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.merchant(t, "0902000001", shopID)
	_, err := f.webhookClient(t, shopID).CreateWebhookEndpoint(t.Context(), &walletv1.CreateWebhookEndpointRequest{Url: f.receiver.url})
	require.NoError(t, err)
	f.paid(t)
	id := f.deliveries(t)[0].GetId()
	f.receiver.status.Store(http.StatusServiceUnavailable)

	refused := f.webhooks.Deliver(t.Context(), uuid.MustParse(id))
	require.NoError(t, f.webhooks.Abandon(t.Context(), uuid.MustParse(id)))
	failed := f.deliveries(t)[0]
	f.receiver.status.Store(http.StatusOK)
	redelivered, err := f.webhookClient(t, shopID).RedeliverWebhook(t.Context(), &walletv1.RedeliverWebhookRequest{DeliveryId: id})
	require.NoError(t, err)
	require.NoError(t, f.webhooks.Deliver(t.Context(), uuid.MustParse(id)))

	require.ErrorContains(t, refused, "status 503")
	require.Equal(t, walletv1.WebhookDeliveryStatus_WEBHOOK_DELIVERY_STATUS_FAILED, failed.GetStatus())
	require.Equal(t, int32(http.StatusServiceUnavailable), failed.GetLastStatusCode())
	require.Equal(t, walletv1.WebhookDeliveryStatus_WEBHOOK_DELIVERY_STATUS_PENDING, redelivered.GetDelivery().GetStatus())
	done := f.deliveries(t)[0]
	require.Equal(t, walletv1.WebhookDeliveryStatus_WEBHOOK_DELIVERY_STATUS_SUCCEEDED, done.GetStatus())
	require.Equal(t, int32(2), done.GetAttempts())
	got := f.receiver.received()
	require.Equal(t, got[0].header.Get("webhook-id"), got[1].header.Get("webhook-id"), "a retry keeps the webhook-id")
}

func TestWebhookService_RedeliveringAPendingDeliveryChangesNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.merchant(t, "0902000001", shopID)
	_, err := f.webhookClient(t, shopID).CreateWebhookEndpoint(t.Context(), &walletv1.CreateWebhookEndpointRequest{Url: f.receiver.url})
	require.NoError(t, err)
	f.paid(t)
	before := f.deliveries(t)[0]

	redelivered, err := f.webhookClient(t, shopID).RedeliverWebhook(t.Context(), &walletv1.RedeliverWebhookRequest{DeliveryId: before.GetId()})

	require.NoError(t, err)
	require.True(t, proto.Equal(before, redelivered.GetDelivery()), "want %v, got %v", before, redelivered.GetDelivery())
}

func TestWebhookService_Refuses(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.merchant(t, "0902000001", shopID)
	f.merchant(t, "0902000002", otherShop)
	_, err := f.webhookClient(t, shopID).CreateWebhookEndpoint(t.Context(), &walletv1.CreateWebhookEndpointRequest{Url: f.receiver.url})
	require.NoError(t, err)
	f.paid(t)
	delivery := f.deliveries(t)[0].GetId()
	for range 4 {
		_, err := f.webhookClient(t, shopID).CreateWebhookEndpoint(t.Context(), &walletv1.CreateWebhookEndpointRequest{Url: f.receiver.url})
		require.NoError(t, err)
	}
	tests := []struct {
		name       string
		call       func() error
		wantCode   string
		wantReason string
	}{
		{name: "a sixth endpoint", call: func() error {
			_, err := f.webhookClient(t, shopID).CreateWebhookEndpoint(t.Context(), &walletv1.CreateWebhookEndpointRequest{Url: f.receiver.url})
			return err
		}, wantCode: "FailedPrecondition", wantReason: "webhook_endpoint_limit"},
		{name: "a URL that is not http", call: func() error {
			_, err := f.webhookClient(t, otherShop).CreateWebhookEndpoint(t.Context(), &walletv1.CreateWebhookEndpointRequest{Url: "ftp://shop.example/hooks"})
			return err
		}, wantCode: "InvalidArgument", wantReason: "validation_failed"},
		{name: "another merchant's delivery", call: func() error {
			_, err := f.webhookClient(t, otherShop).RedeliverWebhook(t.Context(), &walletv1.RedeliverWebhookRequest{DeliveryId: delivery})
			return err
		}, wantCode: "NotFound", wantReason: "not_found"},
		{name: "an unknown endpoint", call: func() error {
			_, err := f.webhookClient(t, shopID).DisableWebhookEndpoint(t.Context(), &walletv1.DisableWebhookEndpointRequest{EndpointId: key()})
			return err
		}, wantCode: "NotFound", wantReason: "not_found"},
		{name: "a page token this API never gave", call: func() error {
			_, err := f.webhookClient(t, shopID).ListWebhookDeliveries(t.Context(), &walletv1.ListWebhookDeliveriesRequest{PageToken: "AAAA"})
			return err
		}, wantCode: "InvalidArgument", wantReason: "validation_failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requireStatus(t, tt.call(), tt.wantCode, tt.wantReason)
		})
	}
}

func TestWebhookService_DisabledEndpointsGetNothingNew(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.merchant(t, "0902000001", shopID)
	created, err := f.webhookClient(t, shopID).CreateWebhookEndpoint(t.Context(), &walletv1.CreateWebhookEndpointRequest{Url: f.receiver.url})
	require.NoError(t, err)

	_, err = f.webhookClient(t, shopID).DisableWebhookEndpoint(t.Context(), &walletv1.DisableWebhookEndpointRequest{EndpointId: created.GetEndpoint().GetId()})
	require.NoError(t, err)
	f.paid(t)

	require.Empty(t, f.deliveries(t))
}

func TestWebhookService_PagesNewestFirst(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.merchant(t, "0902000001", shopID)
	_, err := f.webhookClient(t, shopID).CreateWebhookEndpoint(t.Context(), &walletv1.CreateWebhookEndpointRequest{Url: f.receiver.url})
	require.NoError(t, err)
	f.paid(t)

	first, err := f.webhookClient(t, shopID).ListWebhookDeliveries(t.Context(), &walletv1.ListWebhookDeliveriesRequest{PageSize: 1})
	require.NoError(t, err)
	second, err := f.webhookClient(t, shopID).ListWebhookDeliveries(t.Context(), &walletv1.ListWebhookDeliveriesRequest{PageSize: 1, PageToken: first.GetNextPageToken()})
	require.NoError(t, err)

	require.Equal(t, "payment.captured", first.GetDeliveries()[0].GetEventType())
	require.NotEmpty(t, first.GetNextPageToken())
	require.Equal(t, "payment.authorized", second.GetDeliveries()[0].GetEventType())
	require.Empty(t, second.GetNextPageToken())
}
