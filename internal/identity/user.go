package identity

import (
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	minPasswordLength = 8
	maxPasswordLength = 128
	maxFullNameLength = 100
)

type RegisterCommand struct {
	PhoneNumber          string
	FullName             string
	Password             string
	PrivacyPolicyVersion string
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
	return nil
}

type LoginCommand struct {
	PhoneNumber string
	Password    string
}

type UserStatus string

const (
	UserActive UserStatus = "active"
	UserClosed UserStatus = "closed"
)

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
