package identity

import (
	"log/slog"
	"regexp"
	"strings"
)

// The masked form shows +84 and two digits, then the last three.
const (
	shownPrefix = 5
	shownSuffix = 3
)

var mobileNumber = regexp.MustCompile(`^\+84[35789][0-9]{8}$`)

// PhoneNumber is a Vietnamese mobile number in E.164 form, such as +84912345678.
type PhoneNumber string

// ParsePhoneNumber accepts the national form 0912345678 or the E.164 form.
func ParsePhoneNumber(s string) (PhoneNumber, error) {
	if rest, ok := strings.CutPrefix(s, "0"); ok {
		s = "+84" + rest
	}
	if !mobileNumber.MatchString(s) {
		return "", ErrInvalidPhoneNumber
	}
	return PhoneNumber(s), nil
}

func (p PhoneNumber) String() string { return string(p) }

// Masked keeps the country code, the first two and the last three digits.
func (p PhoneNumber) Masked() string {
	if len(p) < shownPrefix+shownSuffix {
		return "***"
	}
	return string(p[:shownPrefix]) + "*****" + string(p[len(p)-shownSuffix:])
}

func (p PhoneNumber) LogValue() slog.Value { return slog.StringValue(p.Masked()) }
