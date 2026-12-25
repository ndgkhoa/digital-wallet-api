package reconcile_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/banksim"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
	"github.com/ndgkhoa/digital-wallet-api/internal/reconcile"
)

// day is start's business date; the bank closes its file at the end of it.

// typesOf counts open breaks by type, the shape every scenario checks.
func typesOf(breaks []reconcile.Break, status reconcile.Status) map[reconcile.BreakType]int {
	out := map[reconcile.BreakType]int{}
	for _, b := range breaks {
		if b.Status() == status {
			out[b.Type()]++
		}
	}
	return out
}

// faultyDay books a clean deposit and payout and one of each bank fault.
func (f fixture) faultyDay(tb testing.TB) customer {
	tb.Helper()
	c := f.customer(tb, "0901000001", 5_000_000)
	f.deposit(tb, c, 100_000, banksim.Faults{}, true)
	f.deposit(tb, c, 110_000, banksim.Faults{NoCallback: true}, false)
	f.deposit(tb, c, 120_000, banksim.Faults{DuplicateInFile: true}, true)
	f.deposit(tb, c, 130_000, banksim.Faults{RenumberInFile: true}, true)
	f.payout(tb, c, 200_000, "")
	f.payout(tb, c, 210_000, "wrong-amount")
	f.payout(tb, c, 220_000, "omit-from-file")
	f.payout(tb, c, 230_000, "settle-next-day")
	return c
}

func TestReconcile_FindsEveryBreakTheBankCanMake(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.faultyDay(t)

	f.clock.Advance(24 * time.Hour)
	first := f.fetchAndRun(t, day)
	f.clock.Advance(24 * time.Hour)
	next := f.fetchAndRun(t, after)
	rerun, err := f.service.Run(t.Context(), day)
	require.NoError(t, err)

	require.Equal(t, 3, first.Matched, "the clean deposit and payout, and the first of the listed-twice deposit")
	require.Equal(t, map[reconcile.BreakType]int{
		reconcile.MissingInLedger: 1, reconcile.Duplicate: 1, reconcile.ReferenceDiffers: 1,
		reconcile.AmountDiffers: 1, reconcile.Timing: 2,
	}, first.Breaks)
	require.False(t, first.NextFile)
	require.Equal(t, 1, next.Matched, "the payout settled the next day matches there")
	require.Empty(t, next.Breaks)
	require.Equal(t, 1, rerun.Changed, "the omitted payout is now missing at the bank")
	require.Equal(t, 1, rerun.Cleared, "the payout settled the next day is no break any more")
	require.Equal(t, map[reconcile.BreakType]int{
		reconcile.MissingInLedger: 1, reconcile.Duplicate: 1, reconcile.ReferenceDiffers: 1,
		reconcile.AmountDiffers: 1, reconcile.MissingAtBank: 1,
	}, typesOf(f.breaksOn(t, day), reconcile.Open))
	require.Equal(t, map[reconcile.BreakType]int{reconcile.Timing: 1}, typesOf(f.breaksOn(t, day), reconcile.Resolved))
}

func TestRun_TwiceGivesTheSameBreaks(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.faultyDay(t)
	f.clock.Advance(24 * time.Hour)
	first := f.fetchAndRun(t, day)
	before := f.breaksOn(t, day)

	again, err := f.service.Run(t.Context(), day)

	require.NoError(t, err)
	require.Equal(t, first.Breaks, again.Breaks)
	require.Zero(t, again.Opened+again.Changed+again.Cleared, "a rerun with the same inputs writes nothing")
	require.Equal(t, before, f.breaksOn(t, day))
}

func TestReconcile_SettlementFileWithAMissingAnExtraAndAWrongAmount(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.customer(t, "0901000001", 1_000_000)
	f.payout(t, c, 100_000, "omit-from-file")
	f.deposit(t, c, 200_000, banksim.Faults{NoCallback: true}, false)
	f.payout(t, c, 300_000, "wrong-amount")
	f.clock.Advance(48 * time.Hour)
	_, err := f.service.Fetch(t.Context(), after)
	require.NoError(t, err)
	f.fetchAndRun(t, day)
	operator := f.staff(t, "operator")

	for _, b := range f.breaksOn(t, day) {
		_, err := f.service.Resolve(t.Context(), reconcile.ResolveCommand{Actor: operator, BreakID: b.ID(), Reason: "explained: " + string(b.Type())})
		require.NoError(t, err)
	}

	breaks := f.breaksOn(t, day)
	require.Equal(t, map[reconcile.BreakType]int{
		reconcile.MissingAtBank: 1, reconcile.MissingInLedger: 1, reconcile.AmountDiffers: 1,
	}, typesOf(breaks, reconcile.Resolved))
	for _, b := range breaks {
		require.Equal(t, "explained: "+string(b.Type()), b.Reason())
		require.Equal(t, operator.UserID, b.ResolvedBy())
		require.Equal(t, f.clock.Now(), b.ResolvedAt())
	}
	wrong := breaksOfType(t, breaks, reconcile.AmountDiffers)
	require.Equal(t, int64(300_001), wrong.BankAmount())
	require.Equal(t, int64(300_000), wrong.LedgerAmount())
}

func TestDaily_ReconcilesYesterdayAndRerunsTheDayBefore(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.customer(t, "0901000001", 1_000_000)
	f.payout(t, c, 100_000, "settle-next-day")
	f.clock.Advance(48 * time.Hour)

	got, err := f.service.Daily(t.Context())

	require.NoError(t, err)
	require.Len(t, got, 2)
	require.Equal(t, day, got[0].Date)
	require.True(t, got[0].NextFile)
	require.Empty(t, got[0].Breaks)
	require.Equal(t, after, got[1].Date)
	require.Equal(t, 1, got[1].Matched)
	again, err := f.service.Daily(t.Context())
	require.NoError(t, err)
	require.Equal(t, got, again, "the job may run every hour")
}

func TestImport(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.clock.Advance(24 * time.Hour)
	data := file("2026-12-21,DP01,deposit,DEP-ABCDEFGHIJ,250000,VND")

	first, err := f.service.Import(t.Context(), day, reconcile.Upload, data)
	require.NoError(t, err)
	again, err := f.service.Import(t.Context(), day, reconcile.Upload, data)
	require.NoError(t, err)
	_, conflict := f.service.Import(t.Context(), day, reconcile.Upload, file())
	summary, err := f.service.Run(t.Context(), day)
	require.NoError(t, err)

	require.Equal(t, 1, first.Lines)
	require.Equal(t, reconcile.Upload, first.Source)
	require.Equal(t, first, again, "the same bytes again are the first import")
	require.ErrorIs(t, conflict, reconcile.ErrFileConflict)
	require.Equal(t, map[reconcile.BreakType]int{reconcile.MissingInLedger: 1}, summary.Breaks)
	records, err := f.audit.Of(t.Context(), first.ID)
	require.NoError(t, err)
	require.Len(t, records, 1)
	require.Equal(t, map[string]string{"business_date": "2026-12-21", "source": "upload", "lines": "1"}, records[0].Details)
}

func TestImport_Refuses(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	tests := []struct {
		name    string
		date    time.Time
		data    []byte
		wantErr error
	}{
		{name: "a day that has not ended", date: day, data: file(), wantErr: reconcile.ErrDateNotFinished},
		{name: "a file for another day", date: before, data: file("2026-12-21,DP01,deposit,DEP-1,1,VND"), wantErr: reconcile.ErrInvalidFile},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := f.service.Import(t.Context(), tt.date, reconcile.Upload, tt.data)

			require.ErrorIs(t, err, tt.wantErr)
		})
	}
}

func TestRun_NeedsTheFile(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.clock.Advance(24 * time.Hour)

	_, err := f.service.Run(t.Context(), day)

	require.ErrorIs(t, err, reconcile.ErrFileNotFound)
}

func TestFetch_RefusesADayThatHasNotEnded(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	_, err := f.service.Fetch(t.Context(), day)

	require.ErrorIs(t, err, reconcile.ErrDateNotFinished)
}

func TestRun_HundredThousandLinesWithinAMinute(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.clock.Advance(24 * time.Hour)
	var rows strings.Builder
	rows.WriteString(reconcile.Header + "\n")
	for i := range 100_000 {
		fmt.Fprintf(&rows, "2026-12-21,DP%06d,deposit,DEP-ABCDEFGHIJ,%d,VND\n", i, 1_000+i)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	_, err := f.service.Import(ctx, day, reconcile.FromBank, []byte(rows.String()))
	require.NoError(t, err)
	summary, err := f.service.Run(ctx, day)

	require.NoError(t, err)
	require.Equal(t, 100_000, summary.Opened, "no deposit was booked, so every line is missing in the ledger")
}

func breaksOfType(tb testing.TB, breaks []reconcile.Break, t reconcile.BreakType) reconcile.Break {
	tb.Helper()
	for _, b := range breaks {
		if b.Type() == t {
			return b
		}
	}
	require.FailNow(tb, "no break of type "+string(t))
	return reconcile.Break{}
}

func TestRun_ReadsTheLedgerInsideItsTransaction(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.clock.Advance(24 * time.Hour)
	_, err := f.service.Import(t.Context(), day, reconcile.Upload, file())
	require.NoError(t, err)
	single, err := postgres.Connect(t.Context(), postgres.Config{
		URL: f.database.AppURL, MaxConns: 1, ConnectTimeout: 5 * time.Second,
		StatementTimeout: 15 * time.Second, LockTimeout: 10 * time.Second, IdleInTxSessionTimeout: 10 * time.Second,
	})
	require.NoError(t, err)
	t.Cleanup(single.Close)
	deps := f.deps
	deps.DB = single
	service, err := reconcile.NewService(deps)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	_, err = service.Run(ctx, day)

	require.NoError(t, err, "a run needs one connection: it reads the ledger in its own transaction")
}

func TestTimeliness_CountsDatesReconciledBy0600TheNextDay(t *testing.T) {
	t.Parallel()
	// Offsets from start, 10:00 on the 21st; a date is due at 06:00 the day after.
	type upload struct {
		after time.Duration
		date  int
	}
	tests := []struct {
		name    string
		uploads []upload
		now     time.Duration
		want    reconcile.Timeliness
	}{
		{name: "no file yet", now: 91 * time.Hour},
		{
			name: "in at 01:00, before its deadline", uploads: []upload{{after: 15 * time.Hour, date: 0}}, now: 21 * time.Hour,
			want: reconcile.Timeliness{Days: 1, OnTime: 1},
		},
		{
			name: "in at 07:00, after its deadline", uploads: []upload{{after: 21 * time.Hour, date: 0}}, now: 22 * time.Hour,
			want: reconcile.Timeliness{Days: 1},
		},
		{
			name: "a missing date is late once due", uploads: []upload{{after: 15 * time.Hour, date: 0}}, now: 45 * time.Hour,
			want: reconcile.Timeliness{Days: 2, OnTime: 1},
		},
		{
			name: "a missing date is not counted before it is due", uploads: []upload{{after: 15 * time.Hour, date: 0}}, now: 43 * time.Hour,
			want: reconcile.Timeliness{Days: 1, OnTime: 1},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			for _, u := range tt.uploads {
				f.clock.Advance(u.after - f.clock.Now().Sub(start))
				_, err := f.service.Import(t.Context(), day.AddDate(0, 0, u.date), reconcile.Upload, file())
				require.NoError(t, err)
			}
			f.clock.Advance(tt.now - f.clock.Now().Sub(start))

			got, err := f.service.Timeliness(t.Context())

			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}
