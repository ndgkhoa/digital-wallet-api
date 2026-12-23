package clock_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
)

func TestCalendar_Day(t *testing.T) {
	t.Parallel()
	calendar := mustCalendar(t)

	tests := []struct {
		name      string
		at        time.Time
		wantStart time.Time
	}{
		{
			name:      "last second of the local day stays in that day",
			at:        time.Date(2026, 12, 18, 16, 59, 59, 0, time.UTC),
			wantStart: time.Date(2026, 12, 17, 17, 0, 0, 0, time.UTC),
		},
		{
			name:      "local midnight starts the next day",
			at:        time.Date(2026, 12, 18, 17, 0, 0, 0, time.UTC),
			wantStart: time.Date(2026, 12, 18, 17, 0, 0, 0, time.UTC),
		},
		{
			name:      "early morning local time is the same local day although UTC is still yesterday",
			at:        time.Date(2026, 12, 18, 20, 30, 0, 0, time.UTC),
			wantStart: time.Date(2026, 12, 18, 17, 0, 0, 0, time.UTC),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := calendar.Day(tt.at)

			require.Equal(t, tt.wantStart, got.Start)
			require.Equal(t, tt.wantStart.Add(24*time.Hour), got.End)
			require.True(t, got.Contains(tt.at))
		})
	}
}

func TestCalendar_Month(t *testing.T) {
	t.Parallel()
	calendar := mustCalendar(t)

	tests := []struct {
		name string
		at   time.Time
		want clock.Period
	}{
		{
			name: "first local hour of January belongs to the new year",
			at:   time.Date(2026, 12, 31, 17, 30, 0, 0, time.UTC),
			want: clock.Period{
				Start: time.Date(2026, 12, 31, 17, 0, 0, 0, time.UTC),
				End:   time.Date(2027, 1, 31, 17, 0, 0, 0, time.UTC),
			},
		},
		{
			name: "last local second of February belongs to February",
			at:   time.Date(2026, 2, 28, 16, 59, 59, 0, time.UTC),
			want: clock.Period{
				Start: time.Date(2026, 1, 31, 17, 0, 0, 0, time.UTC),
				End:   time.Date(2026, 2, 28, 17, 0, 0, 0, time.UTC),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := calendar.Month(tt.at)

			require.Equal(t, tt.want, got)
		})
	}
}

func TestNewCalendar_UnknownZone(t *testing.T) {
	t.Parallel()

	_, err := clock.NewCalendar("Mars/Olympus_Mons")

	require.ErrorContains(t, err, "Mars/Olympus_Mons")
}

func TestPeriod_ContainsExcludesEnd(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	period := clock.Period{Start: start, End: start.Add(time.Hour)}

	require.True(t, period.Contains(start))
	require.False(t, period.Contains(period.End))
}

func mustCalendar(tb testing.TB) clock.Calendar {
	tb.Helper()
	calendar, err := clock.NewCalendar("Asia/Ho_Chi_Minh")
	require.NoError(tb, err)
	return calendar
}

func TestCalendar_DateOf(t *testing.T) {
	t.Parallel()
	calendar := mustCalendar(t)
	tests := []struct {
		name string
		at   time.Time
		want time.Time
	}{
		{name: "23:59:59 local time", at: time.Date(2026, 12, 21, 16, 59, 59, 0, time.UTC), want: time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)},
		{name: "00:00:00 local time", at: time.Date(2026, 12, 21, 17, 0, 0, 0, time.UTC), want: time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)},
		{name: "new year's eve after local midnight", at: time.Date(2026, 12, 31, 17, 0, 0, 0, time.UTC), want: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := calendar.DateOf(tt.at)

			require.Equal(t, tt.want, got)
			require.True(t, calendar.DayOn(got).Contains(tt.at), "the date's day holds the instant")
		})
	}
}

func TestCalendar_DayOn(t *testing.T) {
	t.Parallel()
	calendar := mustCalendar(t)

	got := calendar.DayOn(time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC))

	require.Equal(t, clock.Period{
		Start: time.Date(2026, 12, 30, 17, 0, 0, 0, time.UTC),
		End:   time.Date(2026, 12, 31, 17, 0, 0, 0, time.UTC),
	}, got)
}
