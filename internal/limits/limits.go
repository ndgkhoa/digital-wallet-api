// Package limits caps the money a wallet sends per transaction, business day and month.
package limits

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/limits/store"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
)

var ErrExceeded = errors.New("limit exceeded")

// Limits are in minor units of the wallet's currency, fees excluded.
type Limits struct {
	PerTransaction int64
	Daily          int64
	Monthly        int64
}

// Checker sums what a wallet sent in the business day and month of a new operation.
type Checker struct {
	limits   Limits
	calendar clock.Calendar
}

func (l Limits) Validate() error {
	if l.PerTransaction <= 0 || l.Daily < l.PerTransaction || l.Monthly < l.Daily {
		return errors.New("limits must be positive with per transaction <= daily <= monthly")
	}
	return nil
}

func NewChecker(l Limits, calendar clock.Calendar) (*Checker, error) {
	if err := l.Validate(); err != nil {
		return nil, err
	}
	if calendar.Location() == nil {
		return nil, errors.New("limits need a business calendar")
	}
	return &Checker{limits: l, calendar: calendar}, nil
}

// CheckAmount rejects an amount above the per-transaction limit before any lock is taken.
func (c *Checker) CheckAmount(amount int64) error {
	return c.limits.check(amount, 0, 0)
}

// Check must run after the wallet's account is locked, so concurrent sends see each other.
func (c *Checker) Check(ctx context.Context, tx pgx.Tx, walletID uuid.UUID, amount int64, at time.Time) error {
	day, month := c.calendar.Day(at), c.calendar.Month(at)
	sent, err := store.New(tx).SumOutgoing(ctx, store.SumOutgoingParams{
		DayStart: day.Start, WalletID: walletID, MonthStart: month.Start, Until: month.End,
	})
	if err != nil {
		return fmt.Errorf("sum money sent: %w", err)
	}
	return c.limits.check(amount, sent.Day, sent.Month)
}

func (l Limits) check(amount, sentToday, sentThisMonth int64) error {
	switch {
	case amount > l.PerTransaction:
		return fmt.Errorf("%w: %d above %d per transaction", ErrExceeded, amount, l.PerTransaction)
	case sentToday > l.Daily-amount:
		return fmt.Errorf("%w: daily limit %d", ErrExceeded, l.Daily)
	case sentThisMonth > l.Monthly-amount:
		return fmt.Errorf("%w: monthly limit %d", ErrExceeded, l.Monthly)
	}
	return nil
}
