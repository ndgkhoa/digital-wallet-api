package money_test

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/money"
)

func TestAmount_MulBasisPoints(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		amount, bps int64
		want        int64
		wantErr     error
	}{
		{name: "rounds half up", amount: 33_333, bps: 50, want: 167},
		{name: "rounds down below half", amount: 33_299, bps: 50, want: 166},
		{name: "exact half", amount: 1_000_100, bps: 50, want: 5_001},
		{name: "zero rate", amount: 50_000, bps: 0, want: 0},
		{name: "whole amount", amount: 77, bps: 10_000, want: 77},
		{name: "largest amount", amount: math.MaxInt64, bps: 10_000, want: math.MaxInt64},
		{name: "negative amount", amount: -1, bps: 50, wantErr: money.ErrInvalidAmount},
		{name: "negative rate", amount: 1, bps: -1, wantErr: money.ErrInvalidAmount},
		{name: "more than everything", amount: 1, bps: 10_001, wantErr: money.ErrInvalidAmount},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := vnd(t, tt.amount).MulBasisPoints(tt.bps)

			require.ErrorIs(t, err, tt.wantErr)
			require.Equal(t, tt.want, got.Minor())
		})
	}
}

func FuzzAmount_MulBasisPoints(f *testing.F) {
	f.Add(int64(33_333), int64(50))
	f.Fuzz(func(t *testing.T, amount, bps int64) {
		if amount < 0 || bps < 0 || bps > money.BasisPointsPerWhole {
			t.Skip()
		}
		got, err := vnd(t, amount).MulBasisPoints(bps)
		require.NoError(t, err)
		require.GreaterOrEqual(t, got.Minor(), int64(0))
		require.LessOrEqual(t, got.Minor(), amount)
	})
}
