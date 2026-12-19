package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/httpserver"
)

var (
	codeInvalidCredentials    = httpserver.ErrorCode{Status: http.StatusUnauthorized, Code: "invalid_credentials", Title: "Invalid credentials"}
	codePhoneNumberTaken      = httpserver.ErrorCode{Status: http.StatusConflict, Code: "phone_number_taken", Title: "Phone number taken"}
	codePrivacyPolicyOutdated = httpserver.ErrorCode{Status: http.StatusUnprocessableEntity, Code: "privacy_policy_outdated", Title: "Privacy policy outdated"}
)

// domainErrors is the one place that maps domain errors to docs/error-codes.md.
var domainErrors = []struct {
	err    error
	code   httpserver.ErrorCode
	detail string
}{
	{identity.ErrInvalidCredentials, codeInvalidCredentials, "The phone number or password is wrong."},
	{identity.ErrRefreshTokenReused, httpserver.CodeUnauthenticated, "The refresh token was already used, so the session is revoked. Log in again."},
	{identity.ErrInvalidRefreshToken, httpserver.CodeUnauthenticated, "The refresh token is invalid, expired or revoked. Log in again."},
	{identity.ErrPhoneNumberTaken, codePhoneNumberTaken, "The phone number is already registered."},
	{identity.ErrPrivacyPolicyOutdated, codePrivacyPolicyOutdated, "Accept the current privacy policy version."},
	{identity.ErrInvalidPhoneNumber, httpserver.CodeValidationFailed, "The phone number is not a Vietnamese mobile number."},
	{identity.ErrInvalidRegistration, httpserver.CodeValidationFailed, ""},
	{context.DeadlineExceeded, httpserver.CodeServiceUnavailable, "The request took too long. Retry with the same key."},
}

// handlerError answers 503 when the request deadline ran out, because its transaction rolled back and a retry is safe.
func handlerError(c *gin.Context, err error) {
	_ = c.Error(err)
	if c.Writer.Written() {
		return
	}
	for _, mapping := range domainErrors {
		if errors.Is(err, mapping.err) {
			httpserver.AbortWithProblem(c, mapping.code, mapping.detail)
			return
		}
	}
	httpserver.AbortWithProblem(c, httpserver.CodeInternalError, "")
}
