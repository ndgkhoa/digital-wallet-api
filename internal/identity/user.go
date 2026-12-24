package identity

import (
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	// NIST SP 800-63B-4: 15 for a password that alone signs the user in, as here; at most 128 stays above its 64.
	minPasswordLength = 15
	maxPasswordLength = 128
	maxFullNameLength = 100
)

const (
	UserActive UserStatus = "active"
	UserClosed UserStatus = "closed"
)

type RegisterCommand struct {
	PhoneNumber          string
	FullName             string
	Password             string
	PrivacyPolicyVersion string
}

type LoginCommand struct {
	PhoneNumber string
	Password    string
}

type UserStatus string

// Profile is what a user sees about themselves.
type Profile struct {
	UserID      uuid.UUID
	PhoneNumber PhoneNumber
	FullName    string
	Role        Role
	Status      UserStatus
	WalletID    uuid.UUID
	CreatedAt   time.Time
}

func (c RegisterCommand) Validate() error {
	if _, err := ParsePhoneNumber(c.PhoneNumber); err != nil {
		return err
	}
	if n := utf8.RuneCountInString(c.FullName); n < 1 || n > maxFullNameLength {
		return fmt.Errorf("%w: full name must be 1 to %d characters", ErrInvalidRegistration, maxFullNameLength)
	}
	if n := utf8.RuneCountInString(c.Password); n < minPasswordLength || n > maxPasswordLength {
		return fmt.Errorf("%w: password must be %d to %d characters", ErrInvalidRegistration, minPasswordLength, maxPasswordLength)
	}
	if commonPassword(c.Password) {
		return ErrPasswordTooCommon
	}
	return nil
}
