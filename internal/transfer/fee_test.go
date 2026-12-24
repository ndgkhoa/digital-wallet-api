package transfer_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
	"github.com/ndgkhoa/digital-wallet-api/internal/transfer"
)

func TestFeePolicy_Fee(t *testing.T) {
	t.Parallel()
	percentage := transfer.PercentageFee{BasisPoints: 50, Min: 1_000, Max: 10_000}
	tests := []struct {
		name   string
		policy transfer.FeePolicy
		amount int64
		want   int64
	}{
		{name: "free", policy: transfer.FlatFee{}, amount: 50_000, want: 0},
		{name: "flat", policy: transfer.FlatFee{Minor: 1_100}, amount: 50_000, want: 1_100},
		{name: "percentage", policy: percentage, amount: 333_333, want: 1_667},
		{name: "minimum", policy: percentage, amount: 10_000, want: 1_000},
		{name: "maximum", policy: percentage, amount: 50_000_000, want: 10_000},
		{name: "no maximum", policy: transfer.PercentageFee{BasisPoints: 50, Min: 1_000}, amount: 50_000_000, want: 250_000},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := tt.policy.Fee(testkit.VND(t, tt.amount))

			require.NoError(t, err)
			require.Equal(t, tt.want, got.Minor())
		})
	}
}

func TestNewFeePolicy(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name                    string
		flat, bps, minimum, max int64
		want                    transfer.FeePolicy
		wantErr                 string
	}{
		{name: "percentage", bps: 50, minimum: 1_000, max: 10_000, want: transfer.PercentageFee{BasisPoints: 50, Min: 1_000, Max: 10_000}},
		{name: "free when nothing is set", want: transfer.FlatFee{}},
		{name: "negative value", flat: -1, wantErr: "must not be negative"},
		{name: "flat and percentage", flat: 1, bps: 1, wantErr: "flat or a percentage"},
		{name: "more than everything", bps: 10_001, wantErr: "more than 100%"},
		{name: "minimum above maximum", bps: 1, minimum: 10, max: 5, wantErr: "minimum is above its maximum"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := transfer.NewFeePolicy(tt.flat, tt.bps, tt.minimum, tt.max)

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}
