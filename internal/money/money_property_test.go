package money_test

import (
	"math/big"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
	"pgregory.net/rapid"

	"github.com/ndgkhoa/digital-wallet-api/internal/money"
)

func TestAmount_Invariants(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(rt *rapid.T) {
		a := rapid.Int64().Draw(rt, "a")
		b := rapid.Int64().Draw(rt, "b")
		x, err := money.New(a, money.VND)
		require.NoError(rt, err)
		y, err := money.New(b, money.VND)
		require.NoError(rt, err)

		exact := new(big.Int).Add(big.NewInt(a), big.NewInt(b))
		sum, err := x.Add(y)
		if exact.IsInt64() {
			require.NoError(rt, err)
			require.Equal(rt, exact.Int64(), sum.Minor())
			back, err := sum.Sub(y)
			require.NoError(rt, err)
			require.Equal(rt, x, back)
		} else {
			require.ErrorIs(rt, err, money.ErrOverflow)
		}

		exact = new(big.Int).Sub(big.NewInt(a), big.NewInt(b))
		diff, err := x.Sub(y)
		if exact.IsInt64() {
			require.NoError(rt, err)
			require.Equal(rt, exact.Int64(), diff.Minor())
		} else {
			require.ErrorIs(rt, err, money.ErrOverflow)
		}

		parsed, err := money.Parse(strconv.FormatInt(a, 10), money.VND)
		require.NoError(rt, err)
		require.Equal(rt, x, parsed)
	})
}
