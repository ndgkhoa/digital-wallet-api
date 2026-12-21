package transfer_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/transfer"
)

func TestSend_DailyLimitResetsAtLocalMidnight(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice, bob := f.user(t, "0912345678", 200_000_000), f.user(t, "0987654321", 0)
	// 23:59:59 on 21 December in Ho Chi Minh City is 16:59:59 UTC.
	f.clock.Advance(time.Date(2026, 12, 21, 16, 59, 59, 0, time.UTC).Sub(start))
	for range 2 {
		_, err := f.transfers.Send(t.Context(), send(t, alice, bob, 20_000_000, newKey()))
		require.NoError(t, err)
	}
	_, err := f.transfers.Send(t.Context(), send(t, alice, bob, 10_000_001, newKey()))
	require.ErrorIs(t, err, transfer.ErrLimitExceeded)
	_, err = f.transfers.Send(t.Context(), send(t, alice, bob, 10_000_000, newKey()))
	require.NoError(t, err, "exactly the daily limit is allowed")

	f.clock.Advance(time.Second)
	_, err = f.transfers.Send(t.Context(), send(t, alice, bob, 10_000_000, newKey()))
	require.NoError(t, err, "00:00:00 local time starts a new day")
}

func TestSend_MonthlyLimitCountsTheBusinessMonth(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice, bob := f.user(t, "0912345678", 300_000_000), f.user(t, "0987654321", 0)
	// Five days of 20,000,000 from 27 to 31 December reach the 100,000,000 monthly limit.
	f.clock.Advance(time.Date(2026, 12, 27, 3, 0, 0, 0, time.UTC).Sub(start))
	for range 5 {
		_, err := f.transfers.Send(t.Context(), send(t, alice, bob, 20_000_000, newKey()))
		require.NoError(t, err)
		f.clock.Advance(24 * time.Hour)
	}
	// 1 January 09:59 local is still 31 December 02:59 UTC plus a day; move to 31 December 23:59:59 local.
	f.clock.Advance(time.Date(2026, 12, 31, 16, 59, 59, 0, time.UTC).Sub(f.clock.Now()))
	_, err := f.transfers.Send(t.Context(), send(t, alice, bob, 1, newKey()))
	require.ErrorIs(t, err, transfer.ErrLimitExceeded)

	f.clock.Advance(time.Second)
	_, err = f.transfers.Send(t.Context(), send(t, alice, bob, 1, newKey()))
	require.NoError(t, err, "1 January 00:00:00 local time starts a new month")
}
