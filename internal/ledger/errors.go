package ledger

import "errors"

var (
	ErrInvalidEntry      = errors.New("invalid journal entry")
	ErrUnbalancedEntry   = errors.New("journal entry does not balance")
	ErrDuplicateEntry    = errors.New("journal entry already posted")
	ErrInvalidAccount    = errors.New("invalid ledger account")
	ErrAccountNotFound   = errors.New("ledger account not found")
	ErrInsufficientFunds = errors.New("insufficient funds")
)
