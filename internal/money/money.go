// Package money holds amounts as whole minor units of a currency.
package money

import (
	"errors"
	"fmt"
	"math"
	"math/bits"
	"strconv"
)

const VND Currency = "VND"

var (
	ErrUnsupportedCurrency = errors.New("unsupported currency")
	ErrCurrencyMismatch    = errors.New("currencies differ")
	ErrOverflow            = errors.New("amount out of range")
	ErrInvalidAmount       = errors.New("invalid amount")
)

type Currency string

type Amount struct {
	minor    int64
	currency Currency
}

func New(minor int64, currency Currency) (Amount, error) {
	if _, err := ParseCurrency(string(currency)); err != nil {
		return Amount{}, err
	}
	return Amount{minor: minor, currency: currency}, nil
}

func ParseCurrency(code string) (Currency, error) {
	if Currency(code) != VND {
		return "", fmt.Errorf("%w: %q", ErrUnsupportedCurrency, code)
	}
	return VND, nil
}

func Zero(currency Currency) (Amount, error) {
	return New(0, currency)
}

// Parse accepts only canonical integers, so "+5", "05" and "5.0" are rejected.
func Parse(minor string, currency Currency) (Amount, error) {
	value, err := strconv.ParseInt(minor, 10, 64)
	if err != nil {
		if errors.Is(err, strconv.ErrRange) {
			return Amount{}, fmt.Errorf("%w: %q", ErrOverflow, minor)
		}
		return Amount{}, fmt.Errorf("%w: %q", ErrInvalidAmount, minor)
	}
	if strconv.FormatInt(value, 10) != minor {
		return Amount{}, fmt.Errorf("%w: %q", ErrInvalidAmount, minor)
	}
	return New(value, currency)
}

func (a Amount) Minor() int64 {
	return a.minor
}

func (a Amount) Currency() Currency {
	return a.currency
}

func (a Amount) IsZero() bool {
	return a.minor == 0
}

func (a Amount) IsPositive() bool {
	return a.minor > 0
}

func (a Amount) IsNegative() bool {
	return a.minor < 0
}

func (a Amount) Add(b Amount) (Amount, error) {
	if err := a.sameCurrency(b); err != nil {
		return Amount{}, err
	}
	sum := a.minor + b.minor
	if (b.minor > 0 && sum < a.minor) || (b.minor < 0 && sum > a.minor) {
		return Amount{}, fmt.Errorf("%w: %s + %s", ErrOverflow, a, b)
	}
	return Amount{minor: sum, currency: a.currency}, nil
}

func (a Amount) Sub(b Amount) (Amount, error) {
	if err := a.sameCurrency(b); err != nil {
		return Amount{}, err
	}
	diff := a.minor - b.minor
	if (b.minor > 0 && diff > a.minor) || (b.minor < 0 && diff < a.minor) {
		return Amount{}, fmt.Errorf("%w: %s - %s", ErrOverflow, a, b)
	}
	return Amount{minor: diff, currency: a.currency}, nil
}

func (a Amount) Neg() (Amount, error) {
	if a.minor == math.MinInt64 {
		return Amount{}, fmt.Errorf("%w: -(%s)", ErrOverflow, a)
	}
	return Amount{minor: -a.minor, currency: a.currency}, nil
}

func (a Amount) String() string {
	return strconv.FormatInt(a.minor, 10) + " " + string(a.currency)
}

func (a Amount) sameCurrency(b Amount) error {
	if a.currency != b.currency {
		return fmt.Errorf("%w: %s and %s", ErrCurrencyMismatch, a.currency, b.currency)
	}
	return nil
}

const BasisPointsPerWhole = 10_000

// MulBasisPoints rounds half up to a whole minor unit: 33,333 VND at 50 bp is 166.665 VND, so 167 VND.
func (a Amount) MulBasisPoints(bps int64) (Amount, error) {
	if a.minor < 0 || bps < 0 || bps > BasisPointsPerWhole {
		return Amount{}, fmt.Errorf("%w: %s at %d bp", ErrInvalidAmount, a, bps)
	}
	hi, lo := bits.Mul64(uint64(a.minor), uint64(bps))
	lo, carry := bits.Add64(lo, BasisPointsPerWhole/2, 0)
	quotient, _ := bits.Div64(hi+carry, lo, BasisPointsPerWhole)
	return Amount{minor: int64(quotient), currency: a.currency}, nil
}
