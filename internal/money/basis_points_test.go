package money_test

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/money"
)

func TestAmount_MulBasisPoints(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name        string
		amount, bps int64
		want        int64
	}{
		{"rounds half up", 33_333, 50, 167},
		{"rounds down below half", 33_299, 50, 166},
		{"exact half", 1_000_100, 50, 5_001},
		{"zero rate", 50_000, 0, 0},
		{"whole amount", 77, 10_000, 77},
		{"largest amount", math.MaxInt64, 10_000, math.MaxInt64},
	} {
		got, err := vnd(t, tt.amount).MulBasisPoints(tt.bps)
		require.NoError(t, err, tt.name)
		require.Equal(t, tt.want, got.Minor(), tt.name)
	}
	for _, bad := range [][2]int64{{-1, 50}, {1, -1}, {1, 10_001}} {
		_, err := vnd(t, bad[0]).MulBasisPoints(bad[1])
		require.ErrorIs(t, err, money.ErrInvalidAmount)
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
