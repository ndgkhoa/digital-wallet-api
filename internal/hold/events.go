package hold

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// EventType names a change merchants hear about; never renamed once released.
type EventType string

const (
	PaymentAuthorized EventType = "payment.authorized"
	PaymentCaptured   EventType = "payment.captured"
	PaymentReleased   EventType = "payment.released"
	PaymentExpired    EventType = "payment.expired"
	PaymentRefunded   EventType = "payment.refunded"
)

// Event is one change to a payment; Amount is what it moved, zero if nothing.
type Event struct {
	ID      uuid.UUID
	Type    EventType
	Payment Hold
	Amount  int64
	At      time.Time
}

// Events records a change in its transaction, for delivery after commit.
type Events interface {
	PaymentChanged(ctx context.Context, tx pgx.Tx, e Event) error
}

var eventOf = map[operation]EventType{
	opAuthorize: PaymentAuthorized,
	opCapture:   PaymentCaptured,
	opRelease:   PaymentReleased,
	opExpire:    PaymentExpired,
	opRefund:    PaymentRefunded,
}
