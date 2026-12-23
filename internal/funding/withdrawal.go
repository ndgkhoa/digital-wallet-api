package funding

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ndgkhoa/digital-wallet-api/internal/money"
)

const (
	Pending    WithdrawalStatus = "pending"
	Processing WithdrawalStatus = "processing"
	Succeeded  WithdrawalStatus = "succeeded"
	Failed     WithdrawalStatus = "failed"

	withdrawalOperation   = "withdrawal"
	withdrawalHoldKind    = "withdrawal"
	withdrawalSettleKind  = "withdrawal_settled"
	withdrawalReleaseKind = "withdrawal_released"
	reasonBankRejected    = "bank_rejected"
	reasonBankFailed      = "bank_failed"
)

var (
	ErrAmountOutOfRange   = errors.New("amount is zero, negative or above the maximum")
	ErrIdempotencyKey     = errors.New("idempotency key must be 16 to 64 letters, digits, - or _")
	ErrWalletFrozen       = errors.New("wallet is frozen")
	ErrWithdrawalNotFound = errors.New("withdrawal not found")
	ErrInvalidTransition  = errors.New("withdrawal cannot move to that status")
	idempotencyKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)
	failureReasonPattern  = regexp.MustCompile(`^[a-z][a-z_]{0,63}$`)
	withdrawalTransitions = map[WithdrawalStatus][]WithdrawalStatus{
		Pending:    {Processing, Succeeded, Failed},
		Processing: {Succeeded, Failed},
	}
)

type WithdrawalStatus string

// Withdrawal pays a wallet's money to a bank account, via in-flight.
type Withdrawal struct {
	id                uuid.UUID
	reference         string
	walletID          uuid.UUID
	accountID         uuid.UUID
	amount            money.Amount
	bankAccount       sealedAccount
	status            WithdrawalStatus
	failureReason     string
	bankTransactionID string
	holdEntryID       uuid.UUID
	finalEntryID      uuid.UUID
	createdAt         time.Time
	updatedAt         time.Time
}

// WithdrawCommand asks to pay amount from the user's wallet to their bank account.
type WithdrawCommand struct {
	UserID         uuid.UUID
	IdempotencyKey string
	PIN            string
	Amount         money.Amount
	AccountNumber  string
}

func (w Withdrawal) ID() uuid.UUID            { return w.id }
func (w Withdrawal) Reference() string        { return w.reference }
func (w Withdrawal) WalletID() uuid.UUID      { return w.walletID }
func (w Withdrawal) Amount() money.Amount     { return w.amount }
func (w Withdrawal) AccountLast4() string     { return w.bankAccount.last4 }
func (w Withdrawal) Status() WithdrawalStatus { return w.status }
func (w Withdrawal) FailureReason() string    { return w.failureReason }
func (w Withdrawal) CreatedAt() time.Time     { return w.createdAt }
func (w Withdrawal) UpdatedAt() time.Time     { return w.updatedAt }

// Final is true once the money left for the bank or came back to the wallet.
func (w Withdrawal) Final() bool { return w.status == Succeeded || w.status == Failed }

// transition checks the table the database trigger also enforces.
func (w *Withdrawal) transition(to WithdrawalStatus, at time.Time) error {
	if !slices.Contains(withdrawalTransitions[w.status], to) {
		return fmt.Errorf("%w: %s to %s", ErrInvalidTransition, w.status, to)
	}
	w.status, w.updatedAt = to, at
	return nil
}

func (c WithdrawCommand) validate(maxAmount int64) error {
	switch {
	case !idempotencyKeyPattern.MatchString(c.IdempotencyKey):
		return ErrIdempotencyKey
	case !c.Amount.IsPositive() || c.Amount.Minor() > maxAmount:
		return ErrAmountOutOfRange
	case !accountNumberPattern.MatchString(c.AccountNumber):
		return ErrBankAccountInvalid
	}
	return nil
}

// fingerprint uses the keyed hash: a short number's SHA-256 is reversible.
func (c WithdrawCommand) fingerprint(accounts *AccountCipher) [sha256.Size]byte {
	return sha256.Sum256([]byte(strings.Join([]string{c.Amount.String(), string(accounts.lookupOf(c.AccountNumber))}, "\x00")))
}

// bankFailureReason keeps the bank's reason if it is a storable code.
func bankFailureReason(reason string) string {
	if failureReasonPattern.MatchString(reason) {
		return reason
	}
	return reasonBankFailed
}
