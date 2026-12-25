package jobs

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/require"
)

// delivered stands in for a webhook service whose endpoint answers 2xx.
type delivered struct{}

func (delivered) Deliver(context.Context, uuid.UUID) error { return nil }
func (delivered) Abandon(context.Context, uuid.UUID) error { return nil }

func TestWebhookRequestedWorker_LeavesARetryOutOfTheDelay(t *testing.T) {
	t.Parallel()
	delay := NewDelays().Webhook
	w := &WebhookRequestedWorker{webhooks: delivered{}, delay: delay}
	job := &river.Job[WebhookRequestedArgs]{JobRow: &rivertype.JobRow{Attempt: 2, MaxAttempts: 8, CreatedAt: time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC)}}

	err := w.Work(t.Context(), job)

	require.NoError(t, err)
	registry := prometheus.NewRegistry()
	require.NoError(t, registry.Register(delay))
	families, err := registry.Gather()
	require.NoError(t, err)
	require.Zero(t, families[0].GetMetric()[0].GetHistogram().GetSampleCount(), "a retry means the endpoint was down")
}
