package funding

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"

	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
)

const depositReceived = "deposit.received"

var (
	ErrInvalidCallback = errors.New("bank callback is malformed")
	eventTypePattern   = regexp.MustCompile(`^[a-z][a-z_.]{0,63}$`)
)

// Callback is a signed hint from the bank, never proof that money moved.
type Callback struct {
	BankTransactionID string
	EventType         string
	Payload           []byte
}

// Events inserts jobs in the caller's transaction, so they commit together.
type Events interface {
	DepositReported(ctx context.Context, tx pgx.Tx, bankTransactionID string) error
}

type InboxDeps struct {
	DB     *postgres.DB
	Events Events
	Clock  clock.Clock
}

// Inbox stores each callback once and answers fast; jobs do the slow work.
type Inbox struct {
	deps InboxDeps
	repo *repository
}

func NewInbox(deps InboxDeps) (*Inbox, error) {
	if deps.DB == nil || deps.Events == nil || deps.Clock == nil {
		return nil, errors.New("bank inbox needs a database, events and a clock")
	}
	return &Inbox{deps: deps, repo: newRepository(deps.DB.Pool())}, nil
}

// Record reports whether the callback was new; a repeat is accepted and ignored.
func (i *Inbox) Record(ctx context.Context, cb Callback) (bool, error) {
	if cb.BankTransactionID == "" || len(cb.BankTransactionID) > 64 || !eventTypePattern.MatchString(cb.EventType) || !json.Valid(cb.Payload) {
		return false, ErrInvalidCallback
	}
	var stored bool
	err := i.deps.DB.InTx(ctx, func(tx pgx.Tx) error {
		var err error
		stored, err = i.repo.WithTx(tx).insertCallback(ctx, cb, i.deps.Clock.Now(), ids.New())
		if err != nil || !stored || cb.EventType != depositReceived {
			return err
		}
		return i.deps.Events.DepositReported(ctx, tx, cb.BankTransactionID)
	})
	if err != nil {
		return false, fmt.Errorf("record bank callback: %w", err)
	}
	return stored, nil
}
