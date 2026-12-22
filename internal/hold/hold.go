// Package hold reserves a customer's money for a merchant, then captures, releases or refunds it.
package hold

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
)

const (
	Authorized Status = "authorized"
	Captured   Status = "captured"
	Released   Status = "released"
	Expired    Status = "expired"

	// DefaultTTL and MaxTTL follow how long card networks let an authorization stand.
	DefaultTTL = 7 * 24 * time.Hour
	MaxTTL     = 7 * 24 * time.Hour
	MinTTL     = time.Minute

	maxDescriptionRunes = 140
)

var (
	ErrHoldNotFound         = errors.New("payment not found")
	ErrInvalidState         = errors.New("payment is no longer authorized")
	ErrCaptureExceedsHold   = errors.New("capture is more than what is still held")
	ErrRefundExceedsCapture = errors.New("refund is more than what was captured and not refunded")
	ErrAmountOutOfRange     = errors.New("amount is zero, negative or above the maximum")
	ErrIdempotencyKey       = errors.New("idempotency key must be 16 to 64 letters, digits, - or _")
	ErrDescriptionTooLong   = errors.New("description is longer than 140 characters")
	ErrExpiryOutOfRange     = errors.New("expiry must be between one minute and seven days")
	ErrWalletFrozen         = errors.New("wallet is frozen")
	idempotencyKeyPattern   = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)
)

type Status string

// Hold is money taken from a customer's wallet and held for a merchant until captured, released or expired.
type Hold struct {
	id                uuid.UUID
	reference         string
	merchantID        uuid.UUID
	merchantAccountID uuid.UUID
	walletID          uuid.UUID
	accountID         uuid.UUID
	amount            money.Amount
	captured          int64
	released          int64
	refunded          int64
	description       string
	status            Status
	expiresAt         time.Time
	createdAt         time.Time
	updatedAt         time.Time
}

// AuthorizeCommand asks to hold amount in a customer's wallet for the calling merchant.
type AuthorizeCommand struct {
	Merchant       identity.Merchant
	IdempotencyKey string
	WalletID       uuid.UUID
	Amount         money.Amount
	Description    string
	ExpiresIn      time.Duration
}

// ChangeCommand captures, releases or refunds one of the merchant's holds; Amount is empty for a release.
type ChangeCommand struct {
	Merchant       identity.Merchant
	IdempotencyKey string
	HoldID         uuid.UUID
	Amount         money.Amount
}

func (h Hold) ID() uuid.UUID             { return h.id }
func (h Hold) Reference() string         { return h.reference }
func (h Hold) WalletID() uuid.UUID       { return h.walletID }
func (h Hold) Amount() money.Amount      { return h.amount }
func (h Hold) Captured() int64           { return h.captured }
func (h Hold) Released() int64           { return h.released }
func (h Hold) Refunded() int64           { return h.refunded }
func (h Hold) Description() string       { return h.description }
func (h Hold) Status() Status            { return h.status }
func (h Hold) ExpiresAt() time.Time      { return h.expiresAt }
func (h Hold) CreatedAt() time.Time      { return h.createdAt }
func (h Hold) UpdatedAt() time.Time      { return h.updatedAt }
func (h Hold) remaining() int64          { return h.amount.Minor() - h.captured - h.released }
func (h Hold) ownedBy(id uuid.UUID) bool { return h.merchantID == id }

// capture moves part of what is held to the merchant; taking the last of it closes the hold.
func (h *Hold) capture(amount int64, at time.Time) error {
	switch {
	case h.status != Authorized:
		return ErrInvalidState
	case amount > h.remaining():
		return ErrCaptureExceedsHold
	}
	h.captured += amount
	if h.remaining() == 0 {
		h.status = Captured
	}
	h.updatedAt = at
	return nil
}

// release returns what is still held; to is Released for the merchant's call and Expired for the job.
func (h *Hold) release(to Status, at time.Time) (int64, error) {
	if h.status != Authorized {
		return 0, ErrInvalidState
	}
	rest := h.remaining()
	h.released += rest
	h.status, h.updatedAt = to, at
	return rest, nil
}

// refund returns captured money; it never closes or reopens the hold.
func (h *Hold) refund(amount int64, at time.Time) error {
	if amount > h.captured-h.refunded {
		return ErrRefundExceedsCapture
	}
	h.refunded += amount
	h.updatedAt = at
	return nil
}

func validKey(key string) error {
	if !idempotencyKeyPattern.MatchString(key) {
		return ErrIdempotencyKey
	}
	return nil
}

func validAmount(a money.Amount, maxAmount int64) error {
	if !a.IsPositive() || a.Minor() > maxAmount {
		return ErrAmountOutOfRange
	}
	return nil
}

func (c AuthorizeCommand) validate(maxAmount int64) error {
	if err := validKey(c.IdempotencyKey); err != nil {
		return err
	}
	if err := validAmount(c.Amount, maxAmount); err != nil {
		return err
	}
	switch {
	case utf8.RuneCountInString(c.Description) > maxDescriptionRunes || !utf8.ValidString(c.Description):
		return ErrDescriptionTooLong
	case c.ExpiresIn != 0 && (c.ExpiresIn < MinTTL || c.ExpiresIn > MaxTTL):
		return ErrExpiryOutOfRange
	}
	return nil
}

func (c AuthorizeCommand) ttl() time.Duration {
	if c.ExpiresIn == 0 {
		return DefaultTTL
	}
	return c.ExpiresIn
}

func (c AuthorizeCommand) fingerprint() [sha256.Size]byte {
	return sha256.Sum256([]byte(strings.Join([]string{
		c.WalletID.String(), c.Amount.String(), c.Description, strconv.FormatInt(int64(c.ttl()), 10),
	}, "\x00")))
}

func (c ChangeCommand) fingerprint() [sha256.Size]byte {
	return sha256.Sum256([]byte(strings.Join([]string{c.HoldID.String(), c.Amount.String()}, "\x00")))
}

// movement is what one operation posts: amount from debit to credit, under an entry kind.
type movement struct {
	amount int64
	debit  uuid.UUID
	credit uuid.UUID
	kind   string
}

// operate applies op to the hold and says which accounts the money moves between; held is the hold's shard.
func (h *Hold) operate(op operation, amount int64, held uuid.UUID, at time.Time) (movement, error) {
	switch op {
	case opCapture:
		return movement{amount, held, h.merchantAccountID, "hold_captured"}, h.capture(amount, at)
	case opRelease:
		rest, err := h.release(Released, at)
		return movement{rest, held, h.accountID, "hold_released"}, err
	case opExpire:
		if at.Before(h.expiresAt) {
			return movement{}, ErrInvalidState
		}
		rest, err := h.release(Expired, at)
		return movement{rest, held, h.accountID, "hold_expired"}, err
	case opRefund:
		return movement{amount, h.merchantAccountID, h.accountID, "hold_refunded"}, h.refund(amount, at)
	case opAuthorize:
	}
	return movement{}, fmt.Errorf("unknown hold operation %q", op)
}

func (m movement) money(currency money.Currency) (money.Amount, error) {
	return money.New(m.amount, currency)
}
