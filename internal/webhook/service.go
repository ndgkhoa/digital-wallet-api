package webhook

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/hold"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/sealing"
)

// secretBytes is the key length the Standard Webhooks specification suggests, 24 to 64 bytes.
const secretBytes = 32

// Jobs queues a delivery in the transaction that records it.
type Jobs interface {
	WebhookRequested(ctx context.Context, tx pgx.Tx, deliveryID uuid.UUID) error
}

// Config lets local runs use plain http endpoints.
type Config struct {
	AllowHTTP bool
}

type Deps struct {
	DB      *postgres.DB
	Secrets *sealing.Keyring
	Jobs    Jobs
	Sender  *Sender
	Clock   clock.Clock
}

// Service records events for merchants' endpoints, delivers them and lets merchants manage both.
type Service struct {
	cfg  Config
	deps Deps
	repo *repository
}

// payload is what an endpoint receives; its shape never changes once released.
type payload struct {
	ID        uuid.UUID   `json:"id"`
	Type      string      `json:"type"`
	CreatedAt time.Time   `json:"created_at"`
	Data      paymentData `json:"data"`
}

type paymentData struct {
	PaymentID uuid.UUID `json:"payment_id"`
	Reference string    `json:"reference"`
	Status    string    `json:"status"`
	Amount    string    `json:"amount"`
	Captured  string    `json:"captured"`
	Released  string    `json:"released"`
	Refunded  string    `json:"refunded"`
	Moved     string    `json:"moved"`
	Currency  string    `json:"currency"`
}

func NewService(cfg Config, deps Deps) (*Service, error) {
	if deps.DB == nil || deps.Secrets == nil || deps.Jobs == nil || deps.Sender == nil || deps.Clock == nil {
		return nil, errors.New("webhooks need a database, a keyring for secrets, jobs, a sender and a clock")
	}
	return &Service{cfg: cfg, deps: deps, repo: newRepository(deps.DB.Pool())}, nil
}

// CreateEndpoint returns the endpoint and its secret; the secret is never shown again.
func (s *Service) CreateEndpoint(ctx context.Context, merchantID uuid.UUID, rawURL string) (Endpoint, string, error) {
	e, err := newEndpoint(ids.New(), merchantID, rawURL, s.cfg.AllowHTTP, s.deps.Clock.Now())
	if err != nil {
		return Endpoint{}, "", err
	}
	raw := make([]byte, secretBytes)
	if _, err := rand.Read(raw); err != nil {
		return Endpoint{}, "", err
	}
	secret := "whsec_" + base64.StdEncoding.EncodeToString(raw)
	sealed, err := s.deps.Secrets.Seal([]byte(secret), e.id.String())
	if err != nil {
		return Endpoint{}, "", err
	}
	err = s.deps.DB.InTx(ctx, func(tx pgx.Tx) error { return s.repo.WithTx(tx).insertEndpoint(ctx, e, sealed) })
	if err != nil {
		return Endpoint{}, "", fmt.Errorf("create webhook endpoint: %w", err)
	}
	return e, secret, nil
}

// DisableEndpoint stops new deliveries to one of the merchant's endpoints; its log stays.
func (s *Service) DisableEndpoint(ctx context.Context, merchantID, id uuid.UUID) error {
	return s.repo.disableEndpoint(ctx, merchantID, id, s.deps.Clock.Now())
}

// Deliveries pages through the merchant's delivery log, newest first; a zero before starts at the top.
func (s *Service) Deliveries(ctx context.Context, merchantID, before uuid.UUID, limit int) ([]Delivery, error) {
	if before == uuid.Nil {
		before = uuid.Max
	}
	return s.repo.deliveries(ctx, merchantID, before, limit)
}

// Redeliver queues a finished delivery again under its first webhook-id, so the merchant can tell a repeat.
func (s *Service) Redeliver(ctx context.Context, merchantID, id uuid.UUID) (Delivery, error) {
	var d Delivery
	err := s.deps.DB.InTx(ctx, func(tx pgx.Tx) error {
		repo := s.repo.WithTx(tx)
		var err error
		if d, err = repo.lockDelivery(ctx, id); err != nil {
			return err
		}
		if d.merchantID != merchantID {
			return ErrDeliveryNotFound
		}
		if !d.redeliver(s.deps.Clock.Now()) {
			return nil
		}
		if err := repo.updateDelivery(ctx, d); err != nil {
			return err
		}
		return s.deps.Jobs.WebhookRequested(ctx, tx, d.id)
	})
	if err != nil {
		return Delivery{}, fmt.Errorf("redeliver webhook %s: %w", id, err)
	}
	return d, nil
}

// PaymentChanged records one delivery per active endpoint of the merchant, in the payment's transaction.
func (s *Service) PaymentChanged(ctx context.Context, tx pgx.Tx, e hold.Event) error {
	repo := s.repo.WithTx(tx)
	endpoints, err := repo.activeEndpoints(ctx, e.Payment.MerchantID())
	if err != nil || len(endpoints) == 0 {
		return err
	}
	body, err := json.Marshal(paymentPayload(e))
	if err != nil {
		return fmt.Errorf("encode webhook payload: %w", err)
	}
	for _, endpointID := range endpoints {
		d := Delivery{
			id: ids.New(), endpointID: endpointID, eventID: e.ID, eventType: string(e.Type), payload: body,
			status: Pending, createdAt: e.At, updatedAt: e.At,
		}
		if err := repo.insertDelivery(ctx, d); err != nil {
			return err
		}
		if err := s.deps.Jobs.WebhookRequested(ctx, tx, d.id); err != nil {
			return err
		}
	}
	return nil
}

// Deliver sends a pending delivery once and records the answer; any answer but 2xx is an error to retry.
func (s *Service) Deliver(ctx context.Context, id uuid.UUID) error {
	d, err := s.repo.delivery(ctx, id)
	if err != nil || d.status != Pending {
		return err
	}
	secret, err := s.deps.Secrets.Open(d.secret, d.endpointID.String())
	if err != nil {
		return err
	}
	code, sendErr := s.deps.Sender.Send(ctx, d.url, string(secret), d.id.String(), d.payload, s.deps.Clock.Now())
	err = s.deps.DB.InTx(ctx, func(tx pgx.Tx) error {
		repo := s.repo.WithTx(tx)
		locked, err := repo.lockDelivery(ctx, id)
		if err != nil || locked.status != Pending {
			return err
		}
		locked.attempted(code, sendErr, s.deps.Clock.Now())
		return repo.updateDelivery(ctx, locked)
	})
	if err != nil {
		return fmt.Errorf("record webhook attempt %s: %w", id, err)
	}
	return sendErr
}

// Abandon marks a delivery failed once its retries ran out; the merchant may redeliver it.
func (s *Service) Abandon(ctx context.Context, id uuid.UUID) error {
	return s.deps.DB.InTx(ctx, func(tx pgx.Tx) error {
		repo := s.repo.WithTx(tx)
		d, err := repo.lockDelivery(ctx, id)
		if err != nil || d.status != Pending {
			return err
		}
		if err := d.abandon(s.deps.Clock.Now()); err != nil {
			return err
		}
		return repo.updateDelivery(ctx, d)
	})
}

func paymentPayload(e hold.Event) payload {
	p := e.Payment
	minor := func(n int64) string { return strconv.FormatInt(n, 10) }
	return payload{
		ID: e.ID, Type: string(e.Type), CreatedAt: e.At.UTC(),
		Data: paymentData{
			PaymentID: p.ID(), Reference: p.Reference(), Status: string(p.Status()), Amount: minor(p.Amount().Minor()),
			Captured: minor(p.Captured()), Released: minor(p.Released()), Refunded: minor(p.Refunded()),
			Moved: minor(e.Amount), Currency: string(p.Amount().Currency()),
		},
	}
}
