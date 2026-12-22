package reconcile_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"pgregory.net/rapid"

	"github.com/ndgkhoa/digital-wallet-api/internal/reconcile"
)

// drawWindow mixes pairs, lone lines and lone records over three days, from few bank IDs so they collide.
func drawWindow(rt *rapid.T) reconcile.Window {
	dates := rapid.SampledFrom([]time.Time{before, day, after})
	directions := rapid.SampledFrom([]reconcile.Direction{reconcile.Deposit, reconcile.Payout})
	var rows []row
	var records []reconcile.Record
	for range rapid.IntRange(0, 30).Draw(rt, "items") {
		bankID := fmt.Sprintf("B%02d", rapid.IntRange(0, 12).Draw(rt, "bank id"))
		dir := directions.Draw(rt, "direction")
		amount := rapid.Int64Range(1, 4).Draw(rt, "amount")
		r := row{on: dates.Draw(rt, "line on"), bankID: bankID, dir: dir, amount: amount}
		switch rapid.IntRange(0, 2).Draw(rt, "shape") {
		case 0:
			rows = append(rows, r)
		case 1:
			records = append(records, record(rt, dates.Draw(rt, "record on"), bankID, dir, amount))
		default:
			rows = append(rows, r)
			off := rapid.Int64Range(0, 1).Draw(rt, "off by")
			records = append(records, record(rt, dates.Draw(rt, "record on"), bankID, dir, amount+off))
		}
	}
	return reconcile.Window{Date: day, Lines: lines(rt, rows...), Records: records, NextFile: rapid.Bool().Draw(rt, "next file")}
}

// signature names each finding by what it points at, so outcomes from shuffled inputs compare equal.
func signature(o reconcile.Outcome) []string {
	out := make([]string, 0, len(o.Findings))
	for _, f := range o.Findings {
		s := string(f.Type)
		if f.Line != nil {
			s += fmt.Sprintf(" line %s#%d", f.Line.SettledOn().Format(time.DateOnly), f.Line.Number())
		}
		if f.Record != nil {
			s += " record " + f.Record.ID.String()
		}
		out = append(out, s)
	}
	slices.Sort(out)
	return out
}

func TestMatch_Invariants(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(rt *rapid.T) {
		w := drawWindow(rt)

		got := reconcile.Match(w)

		var ownLines int
		for _, line := range w.Lines {
			if line.SettledOn().Equal(day) {
				ownLines++
			}
		}
		lineBreaks, records := 0, map[string]bool{}
		for _, f := range got.Findings {
			require.True(rt, f.Type.Valid())
			require.Equal(rt, f.Type.OwnedByLine(), f.Line != nil, "a break points at the item that owns it")
			if f.Line != nil {
				require.True(rt, f.Line.SettledOn().Equal(day), "a line break belongs to the line's date")
				lineBreaks++
			} else {
				require.True(rt, f.Record.PostedOn.Equal(day), "a record break belongs to the record's date")
			}
			if f.Record != nil {
				require.False(rt, records[f.Record.ID.String()], "a record explains one line at most")
				records[f.Record.ID.String()] = true
			}
		}
		require.Equal(rt, ownLines, got.Matched+lineBreaks, "every line of the day is matched or a break, once")

		shuffled := w
		shuffled.Lines, shuffled.Records = slices.Clone(w.Lines), slices.Clone(w.Records)
		slices.Reverse(shuffled.Lines)
		slices.Reverse(shuffled.Records)
		again := reconcile.Match(shuffled)
		require.Equal(rt, got.Matched, again.Matched)
		require.Equal(rt, signature(got), signature(again), "the same window gives the same breaks")
	})
}

func TestMatch_CleanDayHasNoBreaks(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(rt *rapid.T) {
		var rows []row
		var records []reconcile.Record
		n := rapid.IntRange(0, 40).Draw(rt, "pairs")
		for i := range n {
			bankID := fmt.Sprintf("B%03d", i)
			dir := rapid.SampledFrom([]reconcile.Direction{reconcile.Deposit, reconcile.Payout}).Draw(rt, "direction")
			amount := rapid.Int64Range(1, 1_000_000).Draw(rt, "amount")
			rows = append(rows, row{on: day, bankID: bankID, dir: dir, amount: amount})
			records = append(records, record(rt, day, bankID, dir, amount))
		}

		got := reconcile.Match(reconcile.Window{Date: day, Lines: lines(rt, rows...), Records: records, NextFile: true})

		require.Equal(rt, n, got.Matched)
		require.Empty(rt, got.Findings)
	})
}
