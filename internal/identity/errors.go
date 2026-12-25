package identity

import (
	"errors"
	"fmt"
)

var (
	ErrInvalidPhoneNumber    = errors.New("phone number is not a Vietnamese mobile number")
	ErrInvalidRegistration   = errors.New("registration is invalid")
	ErrPasswordTooCommon     = fmt.Errorf("%w: password is one of the most commonly used", ErrInvalidRegistration)
	ErrPrivacyPolicyOutdated = errors.New("privacy policy version is not the current one")
	ErrPhoneNumberTaken      = errors.New("phone number is already registered")
	ErrInvalidCredentials    = errors.New("phone number or password is wrong")
	ErrInvalidToken          = errors.New("access token is invalid or expired")
	ErrInvalidRefreshToken   = errors.New("refresh token is invalid, expired or revoked")
	ErrRefreshTokenReused    = errors.New("refresh token was already used; the session is revoked")
	ErrUserNotFound          = errors.New("user not found")
	ErrMalformedPasswordHash = errors.New("password hash is malformed")
	ErrWalletFrozen          = errors.New("wallet is frozen")
	ErrWalletUnknown         = errors.New("no wallet has this ID")
	ErrWalletStatus          = errors.New("the wallet's status does not allow this")
	ErrInvalidReason         = errors.New("a reason of 1 to 500 characters is required")
	ErrPINBlocked            = errors.New("PIN is blocked after repeated lockouts; set it again with the password")
)
