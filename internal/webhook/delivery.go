package webhook

import (
	"errors"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/sealing"
)

const maxError = 500

// DeliveryStatus is where one event stands with one endpoint.
type DeliveryStatus string

const (
	Pending   DeliveryStatus = "pending"
	Succeeded DeliveryStatus = "succeeded"
	Failed    DeliveryStatus = "failed"
)

// Delivery is one event for one endpoint, with what its last attempt got back.
type Delivery struct {
	id             uuid.UUID
	endpointID     uuid.UUID
	merchantID     uuid.UUID
	url            string
	secret         sealing.Sealed
	eventID        uuid.UUID
	eventType      string
	payload        []byte
	status         DeliveryStatus
	attempts       int
	lastStatusCode int
	lastError      string
	createdAt      time.Time
	updatedAt      time.Time
	deliveredAt    time.Time
}

func (d Delivery) ID() uuid.UUID          { return d.id }
func (d Delivery) EndpointID() uuid.UUID  { return d.endpointID }
func (d Delivery) EventID() uuid.UUID     { return d.eventID }
func (d Delivery) EventType() string      { return d.eventType }
func (d Delivery) Payload() []byte        { return d.payload }
func (d Delivery) Status() DeliveryStatus { return d.status }
func (d Delivery) Attempts() int          { return d.attempts }
func (d Delivery) LastStatusCode() int    { return d.lastStatusCode }
func (d Delivery) LastError() string      { return d.lastError }
func (d Delivery) CreatedAt() time.Time   { return d.createdAt }
func (d Delivery) UpdatedAt() time.Time   { return d.updatedAt }
func (d Delivery) DeliveredAt() time.Time { return d.deliveredAt }

// attempted records one try; only a 2xx answer delivers.
func (d *Delivery) attempted(statusCode int, sendErr error, at time.Time) {
	d.attempts++
	d.lastStatusCode, d.lastError, d.updatedAt = statusCode, "", at
	if sendErr == nil {
		d.status, d.deliveredAt = Succeeded, at
		return
	}
	d.lastError = truncate(sendErr.Error())
}

// abandon ends a delivery whose retries ran out; the merchant may redeliver it.
func (d *Delivery) abandon(at time.Time) error {
	if d.status != Pending {
		return errors.New("only a pending delivery can be abandoned")
	}
	d.status, d.updatedAt = Failed, at
	return nil
}

// redeliver queues a finished delivery again; a pending one is already queued.
func (d *Delivery) redeliver(at time.Time) bool {
	if d.status == Pending {
		return false
	}
	d.status, d.deliveredAt, d.updatedAt = Pending, time.Time{}, at
	return true
}

func truncate(s string) string {
	if utf8.RuneCountInString(s) <= maxError {
		return s
	}
	return string([]rune(s)[:maxError])
}
