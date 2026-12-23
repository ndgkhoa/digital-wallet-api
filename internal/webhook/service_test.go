package webhook_test

import (
	"bytes"
	"testing"

	"github.com/google/uuid"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/sealing"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
	"github.com/ndgkhoa/digital-wallet-api/internal/webhook"
)

func TestCreateEndpoint_RefusesURLs(t *testing.T) {
	t.Parallel()
	db := testkit.Postgres(t).Connect(t)
	secrets, err := sealing.NewKeyring(map[string][]byte{"w1": bytes.Repeat([]byte{7}, sealing.KeySize)}, "w1")
	require.NoError(t, err)
	service, err := webhook.NewService(webhook.Config{}, webhook.Deps{
		DB: db, Secrets: secrets, Jobs: testkit.NoWebhookJobs{}, Sender: webhook.NewSender(webhook.SenderConfig{}), Clock: testkit.NewClock(at),
	})
	require.NoError(t, err)
	tests := []struct {
		name string
		url  string
	}{
		{name: "plain http outside local runs", url: "http://shop.example/hooks"},
		{name: "credentials in the URL", url: "https://user:pass@shop.example/hooks"},
		{name: "no host", url: "https:///hooks"},
		{name: "a fragment", url: "https://shop.example/hooks#x"},
		{name: "another scheme", url: "ftp://shop.example/hooks"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, _, err := service.CreateEndpoint(t.Context(), ids.New(), tt.url)

			require.ErrorIs(t, err, webhook.ErrInvalidURL)
		})
	}
}

func TestNewService_Rejects(t *testing.T) {
	t.Parallel()

	_, err := webhook.NewService(webhook.Config{}, webhook.Deps{})

	require.ErrorContains(t, err, "webhooks need")
}

func TestDeliveries_FinishedOnesAreLeftAlone(t *testing.T) {
	t.Parallel()
	db := testkit.Postgres(t).Connect(t)
	service := testkit.Webhooks(t, db, testkit.NewClock(at), testkit.NoWebhookJobs{}, webhook.SenderConfig{})
	unknown := ids.New()

	deliver := service.Deliver(t.Context(), unknown)
	abandon := service.Abandon(t.Context(), unknown)
	_, redeliver := service.Redeliver(t.Context(), ids.New(), unknown)
	page, err := service.Deliveries(t.Context(), ids.New(), uuid.Nil, 20)

	require.ErrorIs(t, deliver, webhook.ErrDeliveryNotFound)
	require.ErrorIs(t, abandon, webhook.ErrDeliveryNotFound)
	require.ErrorIs(t, redeliver, webhook.ErrDeliveryNotFound)
	require.NoError(t, err)
	require.Empty(t, page)
	require.ErrorIs(t, service.DisableEndpoint(t.Context(), ids.New(), ids.New()), webhook.ErrEndpointNotFound)
}
