package httpapi

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/gin-gonic/gin"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/httpserver"
)

var (
	codeInvalidCredentials    = httpserver.ErrorCode{Status: http.StatusUnauthorized, Code: "invalid_credentials", Title: "Invalid credentials"}
	codePhoneNumberTaken      = httpserver.ErrorCode{Status: http.StatusConflict, Code: "phone_number_taken", Title: "Phone number taken"}
	codePrivacyPolicyOutdated = httpserver.ErrorCode{Status: http.StatusUnprocessableEntity, Code: "privacy_policy_outdated", Title: "Privacy policy outdated"}
	codeBalanceNotZero        = httpserver.ErrorCode{Status: http.StatusUnprocessableEntity, Code: "balance_not_zero", Title: "Balance not zero"}
	codePasswordIncorrect     = httpserver.ErrorCode{Status: http.StatusUnprocessableEntity, Code: "password_incorrect", Title: "Password incorrect"}
)

// errorMapping is one row from a domain error to docs/error-codes.md.
type errorMapping struct {
	err    error
	code   httpserver.ErrorCode
	detail string
	fields []httpserver.FieldError
}

// domainErrors and moneyErrors are the one place that maps domain errors to docs/error-codes.md.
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

// handlerError answers 503 when the request deadline ran out, because its transaction rolled back and a retry is safe.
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
