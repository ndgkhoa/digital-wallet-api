package webhook

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/sealing"
	"github.com/ndgkhoa/digital-wallet-api/internal/webhook/store"
)

type repository struct {
	q *store.Queries
}

func newRepository(db store.DBTX) *repository {
	return &repository{q: store.New(db)}
}

func (r *repository) WithTx(tx pgx.Tx) *repository {
	return &repository{q: r.q.WithTx(tx)}
}

// insertEndpoint stores the endpoint with its sealed secret, once the merchant is under the limit.
func (r *repository) insertEndpoint(ctx context.Context, e Endpoint, secret sealing.Sealed) error {
	if err := r.q.LockMerchantEndpoints(ctx, e.merchantID); err != nil {
		return fmt.Errorf("lock merchant endpoints: %w", err)
	}
	active, err := r.q.CountActiveEndpoints(ctx, e.merchantID)
	if err != nil {
		return fmt.Errorf("count webhook endpoints: %w", err)
	}
	if active >= MaxEndpoints {
		return ErrTooManyEndpoints
	}
	err = r.q.InsertEndpoint(ctx, store.InsertEndpointParams{
		ID: e.id, MerchantID: e.merchantID, Url: e.url, SecretKeyID: secret.KeyID, SecretCiphertext: secret.Ciphertext,
		Status: string(e.status), CreatedAt: e.createdAt, UpdatedAt: e.createdAt,
	})
	if err != nil {
		return fmt.Errorf("insert webhook endpoint: %w", err)
	}
	return nil
}

func (r *repository) disableEndpoint(ctx context.Context, merchantID, id uuid.UUID, at time.Time) error {
	n, err := r.q.DisableEndpoint(ctx, store.DisableEndpointParams{UpdatedAt: at, ID: id, MerchantID: merchantID})
	if err != nil {
		return fmt.Errorf("disable webhook endpoint: %w", err)
	}
	if n == 0 {
		return ErrEndpointNotFound
	}
	return nil
}

func (r *repository) activeEndpoints(ctx context.Context, merchantID uuid.UUID) ([]uuid.UUID, error) {
	ids, err := r.q.ActiveEndpointIDs(ctx, merchantID)
	if err != nil {
		return nil, fmt.Errorf("read webhook endpoints: %w", err)
	}
	return ids, nil
}

func (r *repository) insertDelivery(ctx context.Context, d Delivery) error {
	err := r.q.InsertDelivery(ctx, store.InsertDeliveryParams{
		ID: d.id, EndpointID: d.endpointID, EventID: d.eventID, EventType: d.eventType, Payload: d.payload,
		CreatedAt: d.createdAt, UpdatedAt: d.updatedAt,
	})
	if err != nil {
		return fmt.Errorf("insert webhook delivery: %w", err)
	}
	return nil
}

func (r *repository) delivery(ctx context.Context, id uuid.UUID) (Delivery, error) {
	row, err := r.q.GetDelivery(ctx, id)
	return toDelivery(row, err)
}

func (r *repository) lockDelivery(ctx context.Context, id uuid.UUID) (Delivery, error) {
	row, err := r.q.LockDelivery(ctx, id)
	return toDelivery(store.GetDeliveryRow(row), err)
}

func (r *repository) updateDelivery(ctx context.Context, d Delivery) error {
	params := store.UpdateDeliveryParams{Status: string(d.status), Attempts: int64(d.attempts), UpdatedAt: d.updatedAt, ID: d.id}
	if d.lastStatusCode != 0 {
		code := int64(d.lastStatusCode)
		params.LastStatusCode = &code
	}
	if d.lastError != "" {
		params.LastError = &d.lastError
	}
	if !d.deliveredAt.IsZero() {
		params.DeliveredAt = &d.deliveredAt
	}
	if err := r.q.UpdateDelivery(ctx, params); err != nil {
		return fmt.Errorf("update webhook delivery: %w", err)
	}
	return nil
}

func (r *repository) deliveries(ctx context.Context, merchantID, before uuid.UUID, limit int) ([]Delivery, error) {
	rows, err := r.q.ListDeliveries(ctx, store.ListDeliveriesParams{MerchantID: merchantID, Before: before, RowLimit: int32(limit)})
	if err != nil {
		return nil, fmt.Errorf("list webhook deliveries: %w", err)
	}
	out := make([]Delivery, len(rows))
	for i, row := range rows {
		if out[i], err = toDelivery(store.GetDeliveryRow(row), nil); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func toDelivery(row store.GetDeliveryRow, err error) (Delivery, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return Delivery{}, ErrDeliveryNotFound
	}
	if err != nil {
		return Delivery{}, fmt.Errorf("read webhook delivery: %w", err)
	}
	d := Delivery{
		id: row.ID, endpointID: row.EndpointID, merchantID: row.MerchantID, url: row.Url,
		secret:  sealing.Sealed{KeyID: row.SecretKeyID, Ciphertext: row.SecretCiphertext},
		eventID: row.EventID, eventType: row.EventType, payload: row.Payload, status: DeliveryStatus(row.Status),
		attempts: int(row.Attempts), createdAt: row.CreatedAt.UTC(), updatedAt: row.UpdatedAt.UTC(),
	}
	if row.LastStatusCode != nil {
		d.lastStatusCode = int(*row.LastStatusCode)
	}
	if row.LastError != nil {
		d.lastError = *row.LastError
	}
	if row.DeliveredAt != nil {
		d.deliveredAt = row.DeliveredAt.UTC()
	}
	return d, nil
}
