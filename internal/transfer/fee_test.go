package transfer_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/transfer"
)

func TestFeePolicy_Fee(t *testing.T) {
	t.Parallel()
	percentage := transfer.PercentageFee{BasisPoints: 50, Min: 1_000, Max: 10_000}
	for _, tt := range []struct {
		name   string
		policy transfer.FeePolicy
		amount int64
		want   int64
	}{
		{"free", transfer.FlatFee{}, 50_000, 0},
		{"flat", transfer.FlatFee{Minor: 1_100}, 50_000, 1_100},
		{"percentage", percentage, 333_333, 1_667},
		{"minimum", percentage, 10_000, 1_000},
		{"maximum", percentage, 50_000_000, 10_000},
		{"no maximum", transfer.PercentageFee{BasisPoints: 50, Min: 1_000}, 50_000_000, 250_000},
	} {
		fee, err := tt.policy.Fee(vnd(t, tt.amount))
		require.NoError(t, err, tt.name)
		require.Equal(t, tt.want, fee.Minor(), tt.name)
	}
}

func TestNewFeePolicy(t *testing.T) {
	t.Parallel()
	policy, err := transfer.NewFeePolicy(0, 50, 1_000, 10_000)
	require.NoError(t, err)
	require.Equal(t, transfer.PercentageFee{BasisPoints: 50, Min: 1_000, Max: 10_000}, policy)
	policy, err = transfer.NewFeePolicy(0, 0, 0, 0)
	require.NoError(t, err)
	require.Equal(t, transfer.FlatFee{}, policy)
	for _, bad := range [][4]int64{{-1, 0, 0, 0}, {1, 1, 0, 0}, {0, 10_001, 0, 0}, {0, 1, 10, 5}} {
		_, err := transfer.NewFeePolicy(bad[0], bad[1], bad[2], bad[3])
		require.Error(t, err, "%v", bad)
	}
}
