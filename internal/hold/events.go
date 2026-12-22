package hold

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// EventType names a change merchants hear about; it is never renamed once released.
type EventType string

const (
	PaymentAuthorized EventType = "payment.authorized"
	PaymentCaptured   EventType = "payment.captured"
	PaymentReleased   EventType = "payment.released"
	PaymentExpired    EventType = "payment.expired"
	PaymentRefunded   EventType = "payment.refunded"
)

// Event is one change to a payment; Amount is what this change moved, zero when nothing did.
type Event struct {
	ID      uuid.UUID
	Type    EventType
	Payment Hold
	Amount  int64
	At      time.Time
}

// Events records a payment change in the transaction that made it, for delivery after commit.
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
