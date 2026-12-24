package transfer

import "errors"

var (
	ErrAmountOutOfRange = errors.New("amount is zero, negative or above the maximum")
	ErrNoteTooLong      = errors.New("note is longer than 140 characters")
	ErrSameWallet       = errors.New("sender and recipient are the same wallet")
	ErrWalletFrozen     = errors.New("wallet is frozen")
	ErrTransferNotFound = errors.New("transfer not found")
)
