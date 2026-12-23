package limits_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/limits"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
)

func TestNewChecker_Rejects(t *testing.T) {
	t.Parallel()
	calendar, err := clock.NewCalendar("Asia/Ho_Chi_Minh")
	require.NoError(t, err)
	tests := []struct {
		name     string
		limits   limits.Limits
		calendar clock.Calendar
		wantErr  string
	}{
		{name: "zero per transaction", limits: limits.Limits{Daily: 1, Monthly: 1}, calendar: calendar, wantErr: "positive"},
		{name: "daily below per transaction", limits: limits.Limits{PerTransaction: 2, Daily: 1, Monthly: 2}, calendar: calendar, wantErr: "per transaction <= daily"},
		{name: "monthly below daily", limits: limits.Limits{PerTransaction: 1, Daily: 2, Monthly: 1}, calendar: calendar, wantErr: "<= monthly"},
		{name: "no calendar", limits: limits.Limits{PerTransaction: 1, Daily: 1, Monthly: 1}, wantErr: "business calendar"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := limits.NewChecker(tt.limits, tt.calendar)

			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestChecker_CheckAmount(t *testing.T) {
	t.Parallel()
	calendar, err := clock.NewCalendar("Asia/Ho_Chi_Minh")
	require.NoError(t, err)
	checker, err := limits.NewChecker(limits.Limits{PerTransaction: 100, Daily: 200, Monthly: 300}, calendar)
	require.NoError(t, err)

	require.NoError(t, checker.CheckAmount(100))
	require.ErrorIs(t, checker.CheckAmount(101), limits.ErrExceeded)
}
