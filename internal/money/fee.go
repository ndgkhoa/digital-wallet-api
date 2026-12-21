package money

import (
	"errors"
	"fmt"
	"math/bits"
)

const basisPointsPerWhole = 10_000

// FeePolicy is a flat fee, or a percentage in basis points clamped to Min and Max when Max is above zero.
type FeePolicy struct {
	Flat        int64
	BasisPoints int64
	Min         int64
	Max         int64
}

func (p FeePolicy) Validate() error {
	switch {
	case p.Flat < 0 || p.BasisPoints < 0 || p.Min < 0 || p.Max < 0:
		return errors.New("fee policy values must not be negative")
	case p.Flat > 0 && p.BasisPoints > 0:
		return errors.New("fee policy is flat or a percentage, not both")
	case p.BasisPoints > basisPointsPerWhole:
		return errors.New("fee policy cannot charge more than 100%")
	case p.Max > 0 && p.Min > p.Max:
		return errors.New("fee policy minimum is above its maximum")
	}
	return nil
}

// Fee rounds a percentage half up to a whole minor unit: 33,333 đ at 50 bp is 166.665 đ, so 167 đ.
func (p FeePolicy) Fee(a Amount) (Amount, error) {
	if a.minor < 0 {
		return Amount{}, fmt.Errorf("%w: fee of %s", ErrInvalidAmount, a)
	}
	if p.BasisPoints == 0 {
		return Amount{minor: p.Flat, currency: a.currency}, nil
	}
	fee, err := mulBasisPointsHalfUp(uint64(a.minor), uint64(p.BasisPoints))
	if err != nil {
		return Amount{}, fmt.Errorf("fee of %s: %w", a, err)
	}
	fee = max(fee, p.Min)
	if p.Max > 0 {
		fee = min(fee, p.Max)
	}
	return Amount{minor: fee, currency: a.currency}, nil
}

func mulBasisPointsHalfUp(amount, bps uint64) (int64, error) {
	hi, lo := bits.Mul64(amount, bps)
	lo, carry := bits.Add64(lo, basisPointsPerWhole/2, 0)
	hi += carry
	if hi >= basisPointsPerWhole {
		return 0, ErrOverflow
	}
	quotient, _ := bits.Div64(hi, lo, basisPointsPerWhole)
	return int64(quotient), nil
}
