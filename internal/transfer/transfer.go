// Package transfer moves money between two wallets in one journal entry.
package transfer

import (
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
)

const (
	operation      = "transfer"
	maxNoteRunes   = 140
	referenceChars = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
)

var (
	ErrAmountOutOfRange = errors.New("amount is zero, negative or above the maximum")
	ErrNoteTooLong      = errors.New("note is longer than 140 characters")
	ErrIdempotencyKey   = errors.New("idempotency key must be 16 to 64 letters, digits, - or _")
	ErrSameWallet       = errors.New("sender and recipient are the same wallet")
	ErrWalletFrozen     = errors.New("wallet is frozen")
	ErrLimitExceeded    = errors.New("transfer limit exceeded")
	ErrTransferNotFound = errors.New("transfer not found")

	idempotencyKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)
)

type Status string

const (
	Completed Status = "completed"
	Rejected  Status = "rejected"
)

type Transfer struct {
	ID                uuid.UUID
	Reference         string
	SenderWalletID    uuid.UUID
	RecipientWalletID uuid.UUID
	Amount            money.Amount
	Fee               money.Amount
	Note              string
	Status            Status
	FailureCode       string
	EntryID           uuid.UUID
	CreatedAt         time.Time
}

type SendCommand struct {
	SenderID       uuid.UUID
	IdempotencyKey string
	PIN            string
	Recipient      identity.WalletRef
	Amount         money.Amount
	Note           string
}

func (c SendCommand) validate(maxAmount int64) error {
	switch {
	case !idempotencyKeyPattern.MatchString(c.IdempotencyKey):
		return ErrIdempotencyKey
	case !c.Amount.IsPositive() || c.Amount.Minor() > maxAmount:
		return ErrAmountOutOfRange
	case utf8.RuneCountInString(c.Note) > maxNoteRunes || !utf8.ValidString(c.Note):
		return ErrNoteTooLong
	}
	return nil
}

// fingerprint leaves out the PIN, so a retry with the PIN corrected is the same request.
func (c SendCommand) fingerprint() [sha256.Size]byte {
	recipient := c.Recipient.ID.String()
	if c.Recipient.PhoneNumber != "" {
		recipient = c.Recipient.PhoneNumber
		if phone, err := identity.ParsePhoneNumber(recipient); err == nil {
			recipient = phone.String()
		}
	}
	return sha256.Sum256([]byte(strings.Join([]string{recipient, c.Amount.String(), c.Note}, "\x00")))
}

// newReference is TRF- and 10 base32 characters: 50 random bits, and the unique index catches the rest.
func newReference() string {
	raw := make([]byte, 10)
	_, _ = rand.Read(raw)
	for i, b := range raw {
		raw[i] = referenceChars[b&31]
	}
	return "TRF-" + string(raw)
}
