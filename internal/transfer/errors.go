package transfer

import "errors"

var (
	ErrAmountOutOfRange = errors.New("amount is zero, negative or above the maximum")
	ErrNoteTooLong      = errors.New("note is longer than 140 characters")
	ErrIdempotencyKey   = errors.New("idempotency key must be 16 to 64 letters, digits, - or _")
	ErrSameWallet       = errors.New("sender and recipient are the same wallet")
	ErrWalletFrozen     = errors.New("wallet is frozen")
	ErrLimitExceeded    = errors.New("transfer limit exceeded")
	ErrTransferNotFound = errors.New("transfer not found")
)
