package grpcapi

import (
	"context"
	"encoding/base64"
	"errors"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	walletv1 "github.com/ndgkhoa/digital-wallet-api/internal/grpcapi/gen/wallet/v1"
	"github.com/ndgkhoa/digital-wallet-api/internal/webhook"
)

const defaultPageSize = 20

var (
	errInvalidPageToken = errors.New("page_token is not one this API returned")

	deliveryStatuses = map[webhook.DeliveryStatus]walletv1.WebhookDeliveryStatus{
		webhook.Pending:   walletv1.WebhookDeliveryStatus_WEBHOOK_DELIVERY_STATUS_PENDING,
		webhook.Succeeded: walletv1.WebhookDeliveryStatus_WEBHOOK_DELIVERY_STATUS_SUCCEEDED,
		webhook.Failed:    walletv1.WebhookDeliveryStatus_WEBHOOK_DELIVERY_STATUS_FAILED,
	}
)

// webhooks adapts wallet.v1.WebhookService to the webhook service; validation already ran.
type webhooks struct {
	walletv1.UnimplementedWebhookServiceServer
	webhooks *webhook.Service
}

func (w *webhooks) CreateWebhookEndpoint(ctx context.Context, req *walletv1.CreateWebhookEndpointRequest) (*walletv1.CreateWebhookEndpointResponse, error) {
	merchant, err := merchantFrom(ctx)
	if err != nil {
		return nil, err
	}
	endpoint, secret, err := w.webhooks.CreateEndpoint(ctx, merchant.UserID, req.GetUrl())
	if err != nil {
		return nil, err
	}
	return &walletv1.CreateWebhookEndpointResponse{
		Endpoint: &walletv1.WebhookEndpoint{Id: endpoint.ID().String(), Url: endpoint.URL(), CreatedAt: timestamppb.New(endpoint.CreatedAt())},
		Secret:   secret,
	}, nil
}

func (w *webhooks) DisableWebhookEndpoint(ctx context.Context, req *walletv1.DisableWebhookEndpointRequest) (*walletv1.DisableWebhookEndpointResponse, error) {
	merchant, err := merchantFrom(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseID(req.GetEndpointId())
	if err != nil {
		return nil, err
	}
	if err := w.webhooks.DisableEndpoint(ctx, merchant.UserID, id); err != nil {
		return nil, err
	}
	return &walletv1.DisableWebhookEndpointResponse{}, nil
}

func (w *webhooks) ListWebhookDeliveries(ctx context.Context, req *walletv1.ListWebhookDeliveriesRequest) (*walletv1.ListWebhookDeliveriesResponse, error) {
	merchant, err := merchantFrom(ctx)
	if err != nil {
		return nil, err
	}
	before, err := decodePageToken(req.GetPageToken())
	if err != nil {
		return nil, err
	}
	size := int(req.GetPageSize())
	if size == 0 {
		size = defaultPageSize
	}
	deliveries, err := w.webhooks.Deliveries(ctx, merchant.UserID, before, size+1)
	if err != nil {
		return nil, err
	}
	resp := &walletv1.ListWebhookDeliveriesResponse{}
	for i, d := range deliveries {
		if i == size {
			last := deliveries[i-1].ID()
			resp.NextPageToken = base64.RawURLEncoding.EncodeToString(last[:])
			break
		}
		resp.Deliveries = append(resp.Deliveries, toDelivery(d))
	}
	return resp, nil
}

func (w *webhooks) RedeliverWebhook(ctx context.Context, req *walletv1.RedeliverWebhookRequest) (*walletv1.RedeliverWebhookResponse, error) {
	merchant, err := merchantFrom(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseID(req.GetDeliveryId())
	if err != nil {
		return nil, err
	}
	d, err := w.webhooks.Redeliver(ctx, merchant.UserID, id)
	if err != nil {
		return nil, err
	}
	return &walletv1.RedeliverWebhookResponse{Delivery: toDelivery(d)}, nil
}

func toDelivery(d webhook.Delivery) *walletv1.WebhookDelivery {
	out := &walletv1.WebhookDelivery{
		Id: d.ID().String(), EndpointId: d.EndpointID().String(), EventId: d.EventID().String(), EventType: d.EventType(),
		Status: deliveryStatuses[d.Status()], Attempts: int32(d.Attempts()), LastStatusCode: int32(d.LastStatusCode()),
		LastError: d.LastError(), Payload: string(d.Payload()), CreatedAt: timestamppb.New(d.CreatedAt()),
	}
	if at := d.DeliveredAt(); !at.IsZero() {
		out.DeliveredAt = timestamppb.New(at)
	}
	return out
}

func decodePageToken(token string) (uuid.UUID, error) {
	if token == "" {
		return uuid.Nil, nil
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil {
		return uuid.Nil, errInvalidPageToken
	}
	id, err := uuid.FromBytes(raw)
	if err != nil || id.Version() != 7 {
		return uuid.Nil, errInvalidPageToken
	}
	return id, nil
}
