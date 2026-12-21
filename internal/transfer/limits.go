package transfer

import (
	"errors"
	"fmt"
)

// Limits apply to the amount sent, fee excluded, per transfer and per business day and month.
type Limits struct {
	PerTransfer int64
	Daily       int64
	Monthly     int64
}

func (l Limits) Validate() error {
	if l.PerTransfer <= 0 || l.Daily < l.PerTransfer || l.Monthly < l.Daily {
		return errors.New("limits must be positive with per transfer <= daily <= monthly")
	}
	return nil
}

func (l Limits) check(amount, sentToday, sentThisMonth int64) error {
	switch {
	case amount > l.PerTransfer:
		return fmt.Errorf("%w: %d above %d per transfer", ErrLimitExceeded, amount, l.PerTransfer)
	case sentToday > l.Daily-amount:
		return fmt.Errorf("%w: daily limit %d", ErrLimitExceeded, l.Daily)
	case sentThisMonth > l.Monthly-amount:
		return fmt.Errorf("%w: monthly limit %d", ErrLimitExceeded, l.Monthly)
	}
	return nil
}
