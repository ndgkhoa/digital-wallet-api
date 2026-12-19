package identity

import (
	"fmt"
	"unicode/utf8"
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
