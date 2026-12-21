package app

import (
	"errors"
	"fmt"
	"time"

	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/transfer"
)

// MoneyConfig holds the amounts, fees and limits of business-rules.md, in whole đồng.
type MoneyConfig struct {
	MaxAmount        int64         `env:"MAX_AMOUNT" envDefault:"1000000000000"`
	IdempotencyLease time.Duration `env:"IDEMPOTENCY_LEASE" envDefault:"30s"`
	TransferFee      FeeConfig     `envPrefix:"TRANSFER_FEE_"`
	Limits           LimitsConfig  `envPrefix:"LIMIT_"`
}

type FeeConfig struct {
	Flat        int64 `env:"FLAT" envDefault:"0"`
	BasisPoints int64 `env:"BPS" envDefault:"0"`
	Min         int64 `env:"MIN" envDefault:"0"`
	Max         int64 `env:"MAX" envDefault:"0"`
}

// LimitsConfig defaults to 100,000,000 VND a month, the State Bank cap for e-wallets.
type LimitsConfig struct {
	PerTransfer int64 `env:"PER_TRANSFER" envDefault:"20000000"`
	Daily       int64 `env:"DAILY" envDefault:"50000000"`
	Monthly     int64 `env:"MONTHLY" envDefault:"100000000"`
}

func (m MoneyConfig) fees() money.FeePolicy {
	return money.FeePolicy{Flat: m.TransferFee.Flat, BasisPoints: m.TransferFee.BasisPoints, Min: m.TransferFee.Min, Max: m.TransferFee.Max}
}

func (m MoneyConfig) limits() transfer.Limits {
	return transfer.Limits{PerTransfer: m.Limits.PerTransfer, Daily: m.Limits.Daily, Monthly: m.Limits.Monthly}
}

// validate needs the request timeout: a lease shorter than a request could let a retry take over a live one.
func (m MoneyConfig) validate(requestTimeout time.Duration) error {
	var errs []error
	if m.MaxAmount <= 0 {
		errs = append(errs, errors.New("WALLET_MAX_AMOUNT must be positive"))
	}
	if m.IdempotencyLease <= requestTimeout {
		errs = append(errs, errors.New("WALLET_IDEMPOTENCY_LEASE must be longer than WALLET_HTTP_REQUEST_TIMEOUT"))
	}
	if err := m.fees().Validate(); err != nil {
		errs = append(errs, fmt.Errorf("WALLET_TRANSFER_FEE_*: %w", err))
	}
	if err := m.limits().Validate(); err != nil {
		errs = append(errs, fmt.Errorf("WALLET_LIMIT_*: %w", err))
	}
	return errors.Join(errs...)
}
