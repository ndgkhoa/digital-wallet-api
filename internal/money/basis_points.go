package money

import (
	"fmt"
	"math/bits"
)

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
