package httpapi

import (
	"context"
	"errors"
	"math"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ndgkhoa/digital-wallet-api/internal/funding"
	"github.com/ndgkhoa/digital-wallet-api/internal/hold"
	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/limits"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/httpserver"
	"github.com/ndgkhoa/digital-wallet-api/internal/reconcile"
	"github.com/ndgkhoa/digital-wallet-api/internal/transfer"
)

var (
	codeInvalidCredentials    = httpserver.ErrorCode{Status: http.StatusUnauthorized, Code: "invalid_credentials", Title: "Invalid credentials"}
	codePhoneNumberTaken      = httpserver.ErrorCode{Status: http.StatusConflict, Code: "phone_number_taken", Title: "Phone number taken"}
	codePrivacyPolicyOutdated = httpserver.ErrorCode{Status: http.StatusUnprocessableEntity, Code: "privacy_policy_outdated", Title: "Privacy policy outdated"}
	codeBalanceNotZero        = httpserver.ErrorCode{Status: http.StatusUnprocessableEntity, Code: "balance_not_zero", Title: "Balance not zero"}
	codePasswordIncorrect     = httpserver.ErrorCode{Status: http.StatusUnprocessableEntity, Code: "password_incorrect", Title: "Password incorrect"}
)

// domainErrors and moneyErrors map domain errors to docs/error-codes.md.
var domainErrors = []errorMapping{
	{identity.ErrInvalidCredentials, codeInvalidCredentials, "The phone number or password is wrong.", nil},
	{identity.ErrRefreshTokenReused, httpserver.CodeUnauthenticated, "The refresh token was already used, so the session is revoked. Log in again.", nil},
	{identity.ErrInvalidRefreshToken, httpserver.CodeUnauthenticated, "The refresh token is invalid, expired or revoked. Log in again.", nil},
	{identity.ErrPhoneNumberTaken, codePhoneNumberTaken, "The phone number is already registered.", nil},
	{identity.ErrPrivacyPolicyOutdated, codePrivacyPolicyOutdated, "Accept the current privacy policy version.", nil},
	{identity.ErrInvalidPhoneNumber, httpserver.CodeValidationFailed, "The phone number is not a Vietnamese mobile number.", nil},
	{identity.ErrInvalidRegistration, httpserver.CodeValidationFailed, "", nil},
	{identity.ErrUserNotFound, httpserver.CodeUnauthenticated, "The account is closed. Its access token no longer works.", nil},
	{identity.ErrPasswordIncorrect, codePasswordIncorrect, "The password is wrong.", nil},
	{ledger.ErrAccountNotFound, httpserver.CodeNotFound, "", nil},
	{errInvalidCursor, httpserver.CodeValidationFailed, "The cursor is not one this API returned.", []httpserver.FieldError{{Field: "query.cursor", Code: "invalid"}}},
	{identity.ErrBalanceNotZero, codeBalanceNotZero, "Withdraw or transfer the remaining balance before closing the account.", nil},
	{identity.ErrInvalidPIN, httpserver.CodeValidationFailed, "The PIN must be 6 digits.", []httpserver.FieldError{{Field: "pin", Code: "pattern"}}},
	{identity.ErrPINTooSimple, httpserver.CodeValidationFailed, "The PIN must not repeat or count through digits.", []httpserver.FieldError{{Field: "pin", Code: "too_simple"}}},
	{context.DeadlineExceeded, httpserver.CodeServiceUnavailable, "The request took too long. Retry with the same key.", nil},
}

var (
	codeIdempotencyKeyMissing    = httpserver.ErrorCode{Status: http.StatusBadRequest, Code: "idempotency_key_missing", Title: "Idempotency key missing"}
	codeIdempotencyKeyInProgress = httpserver.ErrorCode{Status: http.StatusConflict, Code: "idempotency_key_in_progress", Title: "Idempotency key in progress"}
	codeIdempotencyKeyReused     = httpserver.ErrorCode{Status: http.StatusUnprocessableEntity, Code: "idempotency_key_reused", Title: "Idempotency key reused"}
	codeInsufficientFunds        = httpserver.ErrorCode{Status: http.StatusUnprocessableEntity, Code: "insufficient_funds", Title: "Insufficient funds"}
	codeLimitExceeded            = httpserver.ErrorCode{Status: http.StatusUnprocessableEntity, Code: "limit_exceeded", Title: "Limit exceeded"}
	codeCurrencyNotSupported     = httpserver.ErrorCode{Status: http.StatusUnprocessableEntity, Code: "currency_not_supported", Title: "Currency not supported"}
	codeAmountOutOfRange         = httpserver.ErrorCode{Status: http.StatusUnprocessableEntity, Code: "amount_out_of_range", Title: "Amount out of range"}
	codeSameWallet               = httpserver.ErrorCode{Status: http.StatusUnprocessableEntity, Code: "same_wallet", Title: "Same wallet"}
	codeWalletFrozen             = httpserver.ErrorCode{Status: http.StatusUnprocessableEntity, Code: "wallet_frozen", Title: "Wallet frozen"}
	codeRecipientNotFound        = httpserver.ErrorCode{Status: http.StatusUnprocessableEntity, Code: "recipient_not_found", Title: "Recipient not found"}
	codePINRequired              = httpserver.ErrorCode{Status: http.StatusBadRequest, Code: "pin_required", Title: "PIN required"}
	codePINNotSet                = httpserver.ErrorCode{Status: http.StatusUnprocessableEntity, Code: "pin_not_set", Title: "PIN not set"}
	codePINIncorrect             = httpserver.ErrorCode{Status: http.StatusUnprocessableEntity, Code: "pin_incorrect", Title: "PIN incorrect"}
	codePINLocked                = httpserver.ErrorCode{Status: http.StatusLocked, Code: "pin_locked", Title: "PIN locked"}
	codeInvalidState             = httpserver.ErrorCode{Status: http.StatusConflict, Code: "invalid_state", Title: "Invalid state"}
	codeSecondOperatorRequired   = httpserver.ErrorCode{Status: http.StatusForbidden, Code: "second_operator_required", Title: "Second operator required"}
)

var moneyErrors = []errorMapping{
	{idempotency.ErrInProgress, codeIdempotencyKeyInProgress, "The first request with this key has not finished. Retry with the same key later.", nil},
	{idempotency.ErrReused, codeIdempotencyKeyReused, "This key was used for a different request. Use a new key.", nil},
	{idempotency.ErrLeaseLost, httpserver.CodeServiceUnavailable, "The request took too long. Retry with the same key.", nil},
	{ledger.ErrInsufficientFunds, codeInsufficientFunds, "The balance does not cover the amount and fee.", nil},
	{limits.ErrExceeded, codeLimitExceeded, "The amount would pass a per transaction, daily or monthly limit.", nil},
	{money.ErrUnsupportedCurrency, codeCurrencyNotSupported, "Only VND is enabled.", nil},
	{transfer.ErrAmountOutOfRange, codeAmountOutOfRange, "", nil},
	{money.ErrOverflow, codeAmountOutOfRange, "", nil},
	{transfer.ErrSameWallet, codeSameWallet, "A wallet cannot send to itself.", nil},
	{transfer.ErrWalletFrozen, codeWalletFrozen, "", nil},
	{identity.ErrWalletNotFound, codeRecipientNotFound, "No open wallet has this phone number or ID.", nil},
	{identity.ErrWalletUnknown, httpserver.CodeNotFound, "No wallet has this ID.", nil},
	{identity.ErrWalletStatus, codeInvalidState, "Only an active wallet can be frozen, and only a frozen one unfrozen.", nil},
	{identity.ErrWalletFrozen, codeWalletFrozen, "The wallet is frozen; it cannot close until the freeze is lifted.", nil},
	{identity.ErrInvalidReason, httpserver.CodeValidationFailed, "Give a reason of 1 to 500 characters.", []httpserver.FieldError{{Field: "reason", Code: "length"}}},
	{transfer.ErrTransferNotFound, httpserver.CodeNotFound, "", nil},
	{funding.ErrInvalidCallback, httpserver.CodeValidationFailed, "The callback names no transaction or event type.", nil},
	{funding.ErrAmountOutOfRange, codeAmountOutOfRange, "", nil},
	{funding.ErrIdempotencyKey, httpserver.CodeValidationFailed, "", []httpserver.FieldError{{Field: "header.Idempotency-Key", Code: "pattern"}}},
	{transfer.ErrIdempotencyKey, httpserver.CodeValidationFailed, "", []httpserver.FieldError{{Field: "header.Idempotency-Key", Code: "pattern"}}},
	{money.ErrInvalidAmount, httpserver.CodeValidationFailed, "", []httpserver.FieldError{{Field: "amount", Code: "pattern"}}},
	{funding.ErrWalletFrozen, codeWalletFrozen, "", nil},
	{funding.ErrWithdrawalNotFound, httpserver.CodeNotFound, "", nil},
	{hold.ErrHoldNotFound, httpserver.CodeNotFound, "", nil},
	{hold.ErrInvalidState, codeInvalidState, "The payment was approved already, or its 15 minutes to approve are over.", nil},
	{hold.ErrWalletFrozen, codeWalletFrozen, "", nil},
	{hold.ErrIdempotencyKey, httpserver.CodeValidationFailed, "", []httpserver.FieldError{{Field: "header.Idempotency-Key", Code: "pattern"}}},
	{funding.ErrBankAccountInvalid, httpserver.CodeValidationFailed, "The bank account number must be 6 to 19 digits.", []httpserver.FieldError{{Field: "bank_account.account_number", Code: "pattern"}}},
	{identity.ErrPINNotSet, codePINNotSet, "Set a transaction PIN before sending money.", nil},
	{identity.ErrPINBlocked, codePINLocked, "Too many wrong PINs in a row. Set a new PIN with your password to unlock it.", nil},
	{reconcile.ErrBreakNotFound, httpserver.CodeNotFound, "", nil},
	{reconcile.ErrInvalidState, codeInvalidState, "The break is resolved already, or has no correction waiting for approval.", nil},
	{reconcile.ErrSecondOperator, codeSecondOperatorRequired, "Another operator must approve or reject a correction you proposed.", nil},
	{reconcile.ErrInvalidAssignee, httpserver.CodeValidationFailed, "Assign the break to an active operator or admin.", []httpserver.FieldError{{Field: "assignee_id", Code: "invalid"}}},
	{reconcile.ErrInvalidReason, httpserver.CodeValidationFailed, "", []httpserver.FieldError{{Field: "reason", Code: "pattern"}}},
	{reconcile.ErrInvalidAdjust, httpserver.CodeValidationFailed, "The adjustment must be a positive amount in the break's currency.", []httpserver.FieldError{{Field: "adjustment", Code: "invalid"}}},
	{reconcile.ErrIdempotencyKey, httpserver.CodeValidationFailed, "", []httpserver.FieldError{{Field: "header.Idempotency-Key", Code: "pattern"}}},
	{transfer.ErrNoteTooLong, httpserver.CodeValidationFailed, "", []httpserver.FieldError{{Field: "note", Code: "max_length"}}},
}

// errorMapping is one row from a domain error to docs/error-codes.md.
type errorMapping struct {
	err    error
	code   httpserver.ErrorCode
	detail string
	fields []httpserver.FieldError
}

// handlerError answers 503 on a deadline: the transaction rolled back, so a retry is safe.
func handlerError(c *gin.Context, err error) {
	_ = c.Error(err)
	if c.Writer.Written() || pinProblem(c, err) {
		return
	}
	for _, mapping := range slices.Concat(moneyErrors, domainErrors) {
		if errors.Is(err, mapping.err) {
			httpserver.AbortWithProblem(c, mapping.code, mapping.detail, mapping.fields...)
			return
		}
	}
	httpserver.AbortWithProblem(c, httpserver.CodeInternalError, "")
}

// pinProblem adds attempts_left or Retry-After to the PIN errors.
func pinProblem(c *gin.Context, err error) bool {
	var incorrect *identity.PINIncorrectError
	var locked *identity.PINLockedError
	switch {
	case errors.As(err, &incorrect):
		httpserver.AbortWithProblemFunc(c, codePINIncorrect, "The PIN is wrong.", func(p *httpserver.Problem) {
			p.AttemptsLeft = &incorrect.AttemptsLeft
		})
	case errors.As(err, &locked):
		wait := max(locked.RetryAfter, time.Second)
		c.Header("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
		httpserver.AbortWithProblemFunc(c, codePINLocked, "Too many wrong PINs. Retry after the time in Retry-After.", func(*httpserver.Problem) {})
	default:
		return false
	}
	return true
}
