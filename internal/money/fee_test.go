package money_test

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/money"
)

func TestFeePolicy_Fee(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name   string
		policy money.FeePolicy
		amount int64
		want   int64
	}{
		{"free", money.FeePolicy{}, 50_000, 0},
		{"flat", money.FeePolicy{Flat: 1_100}, 50_000, 1_100},
		{"rounds half up", money.FeePolicy{BasisPoints: 50}, 33_333, 167},
		{"rounds down below half", money.FeePolicy{BasisPoints: 50}, 33_299, 166},
		{"exact half", money.FeePolicy{BasisPoints: 50}, 1_000_100, 5_001},
		{"minimum", money.FeePolicy{BasisPoints: 50, Min: 1_000, Max: 10_000}, 10_000, 1_000},
		{"maximum", money.FeePolicy{BasisPoints: 50, Min: 1_000, Max: 10_000}, 50_000_000, 10_000},
		{"no maximum", money.FeePolicy{BasisPoints: 50, Min: 1_000}, 50_000_000, 250_000},
		{"whole amount", money.FeePolicy{BasisPoints: 10_000}, 77, 77},
		{"largest amount", money.FeePolicy{BasisPoints: 10_000}, math.MaxInt64, math.MaxInt64},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fee, err := tt.policy.Fee(vnd(t, tt.amount))
			require.NoError(t, err)
			require.Equal(t, tt.want, fee.Minor())
		})
	}
}

func TestFeePolicy_Validate(t *testing.T) {
	t.Parallel()
	require.NoError(t, money.FeePolicy{BasisPoints: 50, Min: 1_000, Max: 10_000}.Validate())
	for _, p := range []money.FeePolicy{
		{Flat: -1},
		{Flat: 1, BasisPoints: 1},
		{BasisPoints: 10_001},
		{BasisPoints: 1, Min: 10, Max: 5},
	} {
		require.Error(t, p.Validate(), "%+v", p)
	}
	_, err := money.FeePolicy{BasisPoints: 1}.Fee(vnd(t, -1))
	require.ErrorIs(t, err, money.ErrInvalidAmount)
}

func FuzzFeePolicy_Fee(f *testing.F) {
	f.Add(int64(33_333), int64(50))
	f.Fuzz(func(t *testing.T, amount, bps int64) {
		if amount < 0 || bps < 0 || bps > 10_000 {
			t.Skip()
		}
		fee, err := money.FeePolicy{BasisPoints: bps}.Fee(vnd(t, amount))
		require.NoError(t, err)
		require.GreaterOrEqual(t, fee.Minor(), int64(0))
		require.LessOrEqual(t, fee.Minor(), amount)
	})
}
