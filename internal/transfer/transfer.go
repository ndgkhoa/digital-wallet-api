// Package transfer moves money between two wallets in one journal entry.
package transfer

import (
	"crypto/rand"
	"crypto/sha256"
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

var idempotencyKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)

type Status string

const (
	Completed Status = "completed"
	Rejected  Status = "rejected"
)

// Transfer is built only by the service, so its fields stay unexported.
type Transfer struct {
	id                uuid.UUID
	reference         string
	senderWalletID    uuid.UUID
	recipientWalletID uuid.UUID
	amount            money.Amount
	fee               money.Amount
	note              string
	status            Status
	failureCode       string
	entryID           uuid.UUID
	createdAt         time.Time
}

func (t Transfer) ID() uuid.UUID                { return t.id }
func (t Transfer) Reference() string            { return t.reference }
func (t Transfer) SenderWalletID() uuid.UUID    { return t.senderWalletID }
func (t Transfer) RecipientWalletID() uuid.UUID { return t.recipientWalletID }
func (t Transfer) Amount() money.Amount         { return t.amount }
func (t Transfer) Fee() money.Amount            { return t.fee }
func (t Transfer) Note() string                 { return t.note }
func (t Transfer) Status() Status               { return t.status }
func (t Transfer) FailureCode() string          { return t.failureCode }
func (t Transfer) EntryID() uuid.UUID           { return t.entryID }
func (t Transfer) CreatedAt() time.Time         { return t.createdAt }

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

// fingerprint leaves out the PIN, so a retry with a corrected PIN matches.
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

// newReference is TRF- plus 10 random base32 characters.
func newReference() string {
	raw := make([]byte, 10)
	_, _ = rand.Read(raw)
	for i, b := range raw {
		raw[i] = referenceChars[b&31]
	}
	return "TRF-" + string(raw)
}
