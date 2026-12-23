package reconcile

import "errors"

var (
	ErrFileNotFound    = errors.New("no settlement file for that date")
	ErrFileConflict    = errors.New("another settlement file was already imported for that date")
	ErrBreakNotFound   = errors.New("settlement break not found")
	ErrInvalidState    = errors.New("settlement break cannot do that in its current status")
	ErrSecondOperator  = errors.New("a correction is approved by an operator other than the one who proposed it")
	ErrInvalidAssignee = errors.New("a break is assigned to an active operator or admin")
	ErrInvalidReason   = errors.New("a resolution needs a reason of 1 to 500 printable characters")
	ErrInvalidAdjust   = errors.New("invalid adjustment")
	ErrIdempotencyKey  = errors.New("idempotency key must be 16 to 64 letters, digits, - or _")
	ErrDateNotFinished = errors.New("a business date is reconciled once it has ended")
)
