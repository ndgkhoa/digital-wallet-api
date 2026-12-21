package httpapi

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/httpserver"
	"github.com/ndgkhoa/digital-wallet-api/internal/transfer"
)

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
)

var moneyErrors = []errorMapping{
	{idempotency.ErrInProgress, codeIdempotencyKeyInProgress, "The first request with this key has not finished. Retry with the same key later.", nil},
	{idempotency.ErrReused, codeIdempotencyKeyReused, "This key was used for a different request. Use a new key.", nil},
	{idempotency.ErrLeaseLost, httpserver.CodeServiceUnavailable, "The request took too long. Retry with the same key.", nil},
	{ledger.ErrInsufficientFunds, codeInsufficientFunds, "The balance does not cover the amount and fee.", nil},
	{transfer.ErrLimitExceeded, codeLimitExceeded, "The transfer would pass a per transfer, daily or monthly limit.", nil},
	{money.ErrUnsupportedCurrency, codeCurrencyNotSupported, "Only VND is enabled.", nil},
	{transfer.ErrAmountOutOfRange, codeAmountOutOfRange, "", nil},
	{money.ErrOverflow, codeAmountOutOfRange, "", nil},
	{transfer.ErrSameWallet, codeSameWallet, "A wallet cannot send to itself.", nil},
	{transfer.ErrWalletFrozen, codeWalletFrozen, "", nil},
	{identity.ErrWalletNotFound, codeRecipientNotFound, "No open wallet has this phone number or ID.", nil},
	{transfer.ErrTransferNotFound, httpserver.CodeNotFound, "", nil},
	{identity.ErrPINNotSet, codePINNotSet, "Set a transaction PIN before sending money.", nil},
	{transfer.ErrNoteTooLong, httpserver.CodeValidationFailed, "", []httpserver.FieldError{{Field: "note", Code: "max_length"}}},
}

// pinProblem answers the two PIN errors that carry more than a code: attempts left, or when to retry.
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
