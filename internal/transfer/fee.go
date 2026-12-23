package transfer

import (
	"errors"

	"github.com/ndgkhoa/digital-wallet-api/internal/money"
)

// FeePolicy is the strategy that prices a transfer; configuration picks one at start-up.
type FeePolicy interface {
	Fee(amount money.Amount) (money.Amount, error)
}

// FlatFee charges the same amount on every transfer.
type FlatFee struct {
	Minor int64
}

// PercentageFee charges basis points of the amount, clamped to Min and to Max when Max is set.
type PercentageFee struct {
	BasisPoints, Min, Max int64
}

// NewFeePolicy is flat unless basis points are set; both at once is a mistake.
func NewFeePolicy(flat, basisPoints, minimum, maximum int64) (FeePolicy, error) {
	switch {
	case flat < 0 || basisPoints < 0 || minimum < 0 || maximum < 0:
		return nil, errors.New("fee values must not be negative")
	case flat > 0 && basisPoints > 0:
		return nil, errors.New("a fee is flat or a percentage, not both")
	case basisPoints > money.BasisPointsPerWhole:
		return nil, errors.New("a fee cannot be more than 100%")
	case maximum > 0 && minimum > maximum:
		return nil, errors.New("fee minimum is above its maximum")
	case basisPoints > 0:
		return PercentageFee{BasisPoints: basisPoints, Min: minimum, Max: maximum}, nil
	}
	return FlatFee{Minor: flat}, nil
}

func (f FlatFee) Fee(amount money.Amount) (money.Amount, error) {
	return money.New(f.Minor, amount.Currency())
}

func (p PercentageFee) Fee(amount money.Amount) (money.Amount, error) {
	fee, err := amount.MulBasisPoints(p.BasisPoints)
	if err != nil {
		return money.Amount{}, err
	}
	minor := max(fee.Minor(), p.Min)
	if p.Max > 0 {
		minor = min(minor, p.Max)
	}
	return money.New(minor, amount.Currency())
}
