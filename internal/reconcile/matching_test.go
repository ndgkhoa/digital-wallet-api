package reconcile_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/reconcile"
)

var (
	before = day.AddDate(0, 0, -1)
	after  = day.AddDate(0, 0, 1)
)

// row is one settlement line for a test: date, bank ID, type and amount.
type row struct {
	on     time.Time
	bankID string
	dir    reconcile.Direction
	amount int64
}

// helperT is what test helpers need, so they also run inside a rapid check and shrink.
type helperT interface {
	require.TestingT
	Helper()
}

// lines parses rows into lines through the real parser, one file per date.
func lines(tb helperT, rows ...row) []reconcile.Line {
	tb.Helper()
	byDate := map[time.Time][]string{}
	var dates []time.Time
	for _, r := range rows {
		if _, ok := byDate[r.on]; !ok {
			dates = append(dates, r.on)
		}
		byDate[r.on] = append(byDate[r.on], fmt.Sprintf("%s,%s,%s,REF-%s,%d,VND", r.on.Format(time.DateOnly), r.bankID, r.dir, r.bankID, r.amount))
	}
	var out []reconcile.Line
	for _, date := range dates {
		parsed, err := reconcile.ParseFile(date, []byte(reconcile.Header+"\n"+strings.Join(byDate[date], "\n")))
		require.NoError(tb, err)
		out = append(out, parsed...)
	}
	return out
}

func records(tb helperT, rows ...row) []reconcile.Record {
	tb.Helper()
	out := make([]reconcile.Record, 0, len(rows))
	for _, r := range rows {
		out = append(out, record(tb, r.on, r.bankID, r.dir, r.amount))
	}
	return out
}

func record(tb helperT, on time.Time, bankID string, dir reconcile.Direction, amount int64) reconcile.Record {
	tb.Helper()
	a, err := money.New(amount, money.VND)
	require.NoError(tb, err)
	return reconcile.Record{ID: ids.New(), Direction: dir, BankID: bankID, Reference: "REF-" + bankID, Amount: a, PostedOn: on}
}

// found lists each finding as type, line bank ID and record bank ID, so cases compare in one line.
func found(o reconcile.Outcome) []string {
	out := make([]string, 0, len(o.Findings))
	for _, f := range o.Findings {
		line, rec := "-", "-"
		if f.Line != nil {
			line = f.Line.BankID()
		}
		if f.Record != nil {
			rec = f.Record.BankID
		}
		out = append(out, fmt.Sprintf("%s %s %s", f.Type, line, rec))
	}
	return out
}

func TestMatch(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		lines       []row
		records     []row
		nextFile    bool
		wantMatched int
		wantFound   []string
	}{
		{
			name:        "same bank ID and amount",
			lines:       []row{{day, "DP01", reconcile.Deposit, 100}},
			records:     []row{{day, "DP01", reconcile.Deposit, 100}},
			wantMatched: 1, wantFound: []string{},
		},
		{
			name:      "same bank ID, another amount",
			lines:     []row{{day, "PO01", reconcile.Payout, 100_001}},
			records:   []row{{day, "PO01", reconcile.Payout, 100_000}},
			wantFound: []string{"amount_differs PO01 PO01"},
		},
		{
			name:        "listed twice",
			lines:       []row{{day, "DP01", reconcile.Deposit, 100}, {day, "DP01", reconcile.Deposit, 100}},
			records:     []row{{day, "DP01", reconcile.Deposit, 100}},
			wantMatched: 1, wantFound: []string{"duplicate DP01 -"},
		},
		{
			name:      "another bank ID, same amount and day",
			lines:     []row{{day, "RN01", reconcile.Deposit, 100}},
			records:   []row{{day, "DP01", reconcile.Deposit, 100}},
			wantFound: []string{"reference_differs RN01 DP01"},
		},
		{
			name:      "another bank ID prefers the same day to the day before",
			lines:     []row{{day, "RN01", reconcile.Deposit, 100}},
			records:   []row{{before, "DP00", reconcile.Deposit, 100}, {day, "DP01", reconcile.Deposit, 100}},
			wantFound: []string{"reference_differs RN01 DP01"},
		},
		{
			name:      "another bank ID and another direction",
			lines:     []row{{day, "RN01", reconcile.Payout, 100}},
			records:   []row{{day, "DP01", reconcile.Deposit, 100}},
			wantFound: []string{"missing_in_ledger RN01 -", "timing - DP01"},
		},
		{
			name:      "only at the bank",
			lines:     []row{{day, "DP01", reconcile.Deposit, 100}},
			records:   nil,
			wantFound: []string{"missing_in_ledger DP01 -"},
		},
		{
			name:      "only in the ledger before the next file",
			records:   []row{{day, "PO01", reconcile.Payout, 100}},
			wantFound: []string{"timing - PO01"},
		},
		{
			name:      "only in the ledger after the next file",
			records:   []row{{day, "PO01", reconcile.Payout, 100}},
			nextFile:  true,
			wantFound: []string{"missing_at_bank - PO01"},
		},
		{
			name:      "settled the next day belongs to the next day",
			lines:     []row{{after, "PO01", reconcile.Payout, 100}},
			records:   []row{{day, "PO01", reconcile.Payout, 100}},
			nextFile:  true,
			wantFound: []string{},
		},
		{
			name:        "posted the day after the bank settled",
			lines:       []row{{day, "DP01", reconcile.Deposit, 100}},
			records:     []row{{after, "DP01", reconcile.Deposit, 100}},
			wantMatched: 1, wantFound: []string{},
		},
		{
			name:      "breaks of the day before are not this day's",
			lines:     []row{{before, "DP00", reconcile.Deposit, 100}},
			records:   []row{{before, "PO00", reconcile.Payout, 5}},
			wantFound: []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := reconcile.Match(reconcile.Window{Date: day, Lines: lines(t, tt.lines...), Records: records(t, tt.records...), NextFile: tt.nextFile})

			require.Equal(t, tt.wantMatched, got.Matched)
			require.ElementsMatch(t, tt.wantFound, found(got))
		})
	}
}

func TestBreakType_OwnedByLine(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		t    reconcile.BreakType
		want bool
	}{
		{name: "missing at the bank is the record's", t: reconcile.MissingAtBank},
		{name: "timing is the record's", t: reconcile.Timing},
		{name: "missing in the ledger is the line's", t: reconcile.MissingInLedger, want: true},
		{name: "amount differs is the line's", t: reconcile.AmountDiffers, want: true},
		{name: "reference differs is the line's", t: reconcile.ReferenceDiffers, want: true},
		{name: "duplicate is the line's", t: reconcile.Duplicate, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			require.True(t, tt.t.Valid())
			require.Equal(t, tt.want, tt.t.OwnedByLine())
		})
	}
	require.False(t, reconcile.BreakType("lost").Valid())
}
