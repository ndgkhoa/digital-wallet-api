package app

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMoneyConfig_Validate(t *testing.T) {
	t.Parallel()
	valid := MoneyConfig{
		MaxAmount: 1_000_000, IdempotencyLease: 30 * time.Second,
		TransferFee: FeeConfig{BasisPoints: 50, Min: 1_000, Max: 10_000},
		Limits:      LimitsConfig{PerTransfer: 10, Daily: 20, Monthly: 30},
	}
	require.NoError(t, valid.validate(10*time.Second))

	for name, tt := range map[string]struct {
		change func(*MoneyConfig)
		want   string
	}{
		"max amount":    {func(m *MoneyConfig) { m.MaxAmount = 0 }, "WALLET_MAX_AMOUNT"},
		"short lease":   {func(m *MoneyConfig) { m.IdempotencyLease = 10 * time.Second }, "WALLET_IDEMPOTENCY_LEASE"},
		"flat and bps":  {func(m *MoneyConfig) { m.TransferFee.Flat = 1 }, "WALLET_TRANSFER_FEE_"},
		"limits order":  {func(m *MoneyConfig) { m.Limits.Daily = 5 }, "WALLET_LIMIT_"},
		"zero transfer": {func(m *MoneyConfig) { m.Limits.PerTransfer = 0 }, "WALLET_LIMIT_"},
	} {
		cfg := valid
		tt.change(&cfg)
		require.ErrorContains(t, cfg.validate(10*time.Second), tt.want, name)
	}
}
