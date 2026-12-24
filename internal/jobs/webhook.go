package jobs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"
)

// webhookTimeout covers the 5 s request and the two short transactions around it.
const webhookTimeout = 15 * time.Second

// webhookRetries is the Svix schedule: about 27 hours, then the delivery fails.
var webhookRetries = []time.Duration{
	5 * time.Second, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 5 * time.Hour, 10 * time.Hour, 10 * time.Hour,
}

// WebhookRequestedArgs names one delivery, inserted with the change it reports.
type WebhookRequestedArgs struct {
	DeliveryID uuid.UUID `json:"delivery_id"`
}

// WebhookDeliverer sends a delivery, and gives it up once its retries ran out.
type WebhookDeliverer interface {
	Deliver(ctx context.Context, id uuid.UUID) error
	Abandon(ctx context.Context, id uuid.UUID) error
}

type WebhookRequestedWorker struct {
	river.WorkerDefaults[WebhookRequestedArgs]
	webhooks WebhookDeliverer
	delay    prometheus.Histogram
}

func (WebhookRequestedArgs) Kind() string { return "webhook.requested" }

func (WebhookRequestedArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: len(webhookRetries) + 1}
}

func (w *WebhookRequestedWorker) Timeout(*river.Job[WebhookRequestedArgs]) time.Duration {
	return webhookTimeout
}

// NextRetry counts from when the failed attempt started, as River recorded it.
func (w *WebhookRequestedWorker) NextRetry(job *river.Job[WebhookRequestedArgs]) time.Time {
	delay := webhookRetries[min(job.Attempt, len(webhookRetries))-1]
	if job.AttemptedAt == nil {
		return time.Time{}
	}
	return job.AttemptedAt.Add(delay)
}

// Work fails the delivery on its last attempt, so the merchant can redeliver.
func (w *WebhookRequestedWorker) Work(ctx context.Context, job *river.Job[WebhookRequestedArgs]) error {
	err := w.webhooks.Deliver(ctx, job.Args.DeliveryID)
	if err == nil {
		// A retry means the endpoint was down, which the objective leaves out.
		if job.Attempt == 1 {
			observeSince(w.delay, job.CreatedAt)
		}
		return nil
	}
	if job.Attempt < job.MaxAttempts {
		return err
	}
	return errors.Join(err, w.webhooks.Abandon(context.WithoutCancel(ctx), job.Args.DeliveryID))
}

func (e *Events) WebhookRequested(ctx context.Context, tx pgx.Tx, deliveryID uuid.UUID) error {
	if _, err := e.client.InsertTx(ctx, tx, WebhookRequestedArgs{DeliveryID: deliveryID}, nil); err != nil {
		return fmt.Errorf("insert webhook.requested: %w", err)
	}
	return nil
}

// LateEvents is built before the River client and attached once it exists.
type LateEvents struct {
	events *Events
}

func (l *LateEvents) Attach(client *river.Client[pgx.Tx]) {
	l.events = NewEvents(client)
}

func (l *LateEvents) WebhookRequested(ctx context.Context, tx pgx.Tx, deliveryID uuid.UUID) error {
	if l.events == nil {
		return errors.New("webhook jobs used before the River client was attached")
	}
	return l.events.WebhookRequested(ctx, tx, deliveryID)
}
