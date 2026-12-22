package testkit

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/sealing"
	"github.com/ndgkhoa/digital-wallet-api/internal/webhook"
)

// NoWebhookJobs stands where a test registers no webhook endpoint, so nothing is ever queued.
type NoWebhookJobs struct{}

func (NoWebhookJobs) WebhookRequested(context.Context, pgx.Tx, uuid.UUID) error {
	return errors.New("this test queues no webhook deliveries")
}

// Webhooks is the real webhook service on a test database, with a fixed secret key and http allowed.
func Webhooks(tb testing.TB, db *postgres.DB, clk clock.Clock, jobs webhook.Jobs, sender webhook.SenderConfig) *webhook.Service {
	tb.Helper()
	secrets, err := sealing.NewKeyring(map[string][]byte{"w1": bytes.Repeat([]byte{7}, sealing.KeySize)}, "w1")
	require.NoError(tb, err)
	service, err := webhook.NewService(webhook.Config{AllowHTTP: true}, webhook.Deps{
		DB: db, Secrets: secrets, Jobs: jobs, Sender: webhook.NewSender(sender), Clock: clk,
	})
	require.NoError(tb, err)
	return service
}
