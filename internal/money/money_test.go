package money_test

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/money"
)

func vnd(tb testing.TB, minor int64) money.Amount {
	tb.Helper()
	amount, err := money.New(minor, money.VND)
	require.NoError(tb, err)
	return amount
}

func TestNew_RejectsUnsupportedCurrency(t *testing.T) {
	t.Parallel()

	_, err := money.New(100, "USD")

	require.ErrorIs(t, err, money.ErrUnsupportedCurrency)
}

func TestParse(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		input   string
		want    int64
		wantErr error
	}{
		{name: "plain", input: "150000", want: 150000},
		{name: "zero", input: "0", want: 0},
		{name: "negative", input: "-5", want: -5},
		{name: "largest", input: "9223372036854775807", want: math.MaxInt64},
		{name: "plus sign", input: "+5", wantErr: money.ErrInvalidAmount},
		{name: "leading zero", input: "05", wantErr: money.ErrInvalidAmount},
		{name: "decimal", input: "5.0", wantErr: money.ErrInvalidAmount},
		{name: "empty", input: "", wantErr: money.ErrInvalidAmount},
		{name: "spaces", input: " 5", wantErr: money.ErrInvalidAmount},
		{name: "too large", input: "9223372036854775808", wantErr: money.ErrOverflow},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := money.Parse(tt.input, money.VND)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got.Minor())
		})
	}
}

func TestAmount_Arithmetic(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		op      func(a, b money.Amount) (money.Amount, error)
		a, b    int64
		want    int64
		wantErr error
	}{
		{name: "add", op: money.Amount.Add, a: 100, b: 50, want: 150},
		{name: "add overflows", op: money.Amount.Add, a: math.MaxInt64, b: 1, wantErr: money.ErrOverflow},
		{name: "add underflows", op: money.Amount.Add, a: math.MinInt64, b: -1, wantErr: money.ErrOverflow},
		{name: "sub", op: money.Amount.Sub, a: 100, b: 150, want: -50},
		{name: "sub overflows", op: money.Amount.Sub, a: math.MaxInt64, b: -1, wantErr: money.ErrOverflow},
		{name: "sub underflows", op: money.Amount.Sub, a: math.MinInt64, b: 1, wantErr: money.ErrOverflow},
		{name: "sub of the smallest value", op: money.Amount.Sub, a: 0, b: math.MinInt64, wantErr: money.ErrOverflow},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := tt.op(vnd(t, tt.a), vnd(t, tt.b))

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, vnd(t, tt.want), got)
		})
	}
}

func TestAmount_Neg(t *testing.T) {
	t.Parallel()

	got, err := vnd(t, 5).Neg()
	require.NoError(t, err)
	require.Equal(t, vnd(t, -5), got)

	_, err = vnd(t, math.MinInt64).Neg()
	require.ErrorIs(t, err, money.ErrOverflow)
}

func TestAmount_RejectsMixedCurrencies(t *testing.T) {
	t.Parallel()

	_, err := vnd(t, 1).Add(money.Amount{})

	require.ErrorIs(t, err, money.ErrCurrencyMismatch)
}

func TestAmount_String(t *testing.T) {
	t.Parallel()

	require.Equal(t, "-150000 VND", vnd(t, -150000).String())
}
