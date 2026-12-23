package reconcile

import (
	"bytes"
	"cmp"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/ndgkhoa/digital-wallet-api/internal/money"
)

const day = 24 * time.Hour

// BreakType says why a line or a record found no clean match.
type BreakType string

const (
	MissingAtBank    BreakType = "missing_at_bank"
	MissingInLedger  BreakType = "missing_in_ledger"
	AmountDiffers    BreakType = "amount_differs"
	ReferenceDiffers BreakType = "reference_differs"
	Duplicate        BreakType = "duplicate"
	Timing           BreakType = "timing"
)

// Record is a deposit or a settled withdrawal as the ledger booked it.
type Record struct {
	ID        uuid.UUID
	Direction Direction
	BankID    string
	Reference string
	Amount    money.Amount
	PostedOn  time.Time
}

// Window is what one date is matched against: the dates on either side hold its timing differences.
type Window struct {
	Date time.Time
	// Lines come from the files of the day before, the day and the day after, as far as imported.
	Lines []Line
	// Records were posted on the day before, the day or the day after.
	Records []Record
	// NextFile says the next day's file is in, so a record still missing there is missing at the bank.
	NextFile bool
}

// Finding is one break; a line-owned break belongs to the line's date, a record-owned one to the record's.
type Finding struct {
	Type   BreakType
	Line   *Line
	Record *Record
}

// Outcome is what one date's matching found.
type Outcome struct {
	Matched  int
	Findings []Finding
}

// amountKey groups records that a line without a known bank ID could be.
type amountKey struct {
	direction Direction
	amount    money.Amount
	date      int64
}

type matcher struct {
	window   Window
	lines    []Line
	records  []Record
	paired   []bool
	consumed []bool
	byBankID map[string]int
	outcome  Outcome
}

func (t BreakType) Valid() bool {
	switch t {
	case MissingAtBank, MissingInLedger, AmountDiffers, ReferenceDiffers, Duplicate, Timing:
		return true
	}
	return false
}

// OwnedByLine says the break is about a row of the bank's file, not a ledger record.
func (t BreakType) OwnedByLine() bool {
	return t != MissingAtBank && t != Timing
}

// Match pairs lines and records in tiers, strictest first, and reports the breaks owned by the window's date.
// It is pure: the same window gives the same outcome in any input order.
func Match(w Window) Outcome {
	m := newMatcher(w)
	m.duplicates()
	m.byKey()
	m.byAmount()
	m.leftovers()
	return m.outcome
}

func newMatcher(w Window) *matcher {
	lines, records := slices.Clone(w.Lines), slices.Clone(w.Records)
	slices.SortFunc(lines, func(a, b Line) int {
		return cmp.Or(a.settledOn.Compare(b.settledOn), cmp.Compare(a.number, b.number))
	})
	slices.SortFunc(records, func(a, b Record) int {
		return cmp.Or(a.PostedOn.Compare(b.PostedOn), bytes.Compare(a.ID[:], b.ID[:]))
	})
	return &matcher{
		window: w, lines: lines, records: records,
		paired: make([]bool, len(lines)), consumed: make([]bool, len(records)), byBankID: map[string]int{},
	}
}

// duplicates keeps the first line of each bank ID and reports the rest.
func (m *matcher) duplicates() {
	for i := range m.lines {
		if _, seen := m.byBankID[m.lines[i].bankID]; seen {
			m.paired[i] = true
			m.lineBreak(Duplicate, i, -1)
			continue
		}
		m.byBankID[m.lines[i].bankID] = i
	}
}

// byKey pairs on the bank's ID: the same amount is a match, another amount a break.
func (m *matcher) byKey() {
	for r := range m.records {
		i, ok := m.byBankID[m.records[r].BankID]
		if !ok || m.paired[i] || m.lines[i].direction != m.records[r].Direction {
			continue
		}
		m.paired[i], m.consumed[r] = true, true
		if m.lines[i].amount == m.records[r].Amount {
			m.matched(i)
			continue
		}
		m.lineBreak(AmountDiffers, i, r)
	}
}

// byAmount pairs what is left by direction and amount within a day, the same date first, then the day before.
func (m *matcher) byAmount() {
	queues := map[amountKey][]int{}
	for r, record := range m.records {
		if _, keyed := m.byBankID[record.BankID]; !keyed && !m.consumed[r] {
			key := amountKey{direction: record.Direction, amount: record.Amount, date: record.PostedOn.Unix()}
			queues[key] = append(queues[key], r)
		}
	}
	for i := range m.lines {
		if m.paired[i] {
			continue
		}
		line := m.lines[i]
		for _, date := range []time.Time{line.settledOn, line.settledOn.Add(-day), line.settledOn.Add(day)} {
			key := amountKey{direction: line.direction, amount: line.amount, date: date.Unix()}
			if queue := queues[key]; len(queue) > 0 {
				queues[key] = queue[1:]
				m.paired[i], m.consumed[queue[0]] = true, true
				m.lineBreak(ReferenceDiffers, i, queue[0])
				break
			}
		}
	}
}

// leftovers are lines no record explains and records the bank has not shown.
func (m *matcher) leftovers() {
	for i := range m.lines {
		if !m.paired[i] {
			m.lineBreak(MissingInLedger, i, -1)
		}
	}
	missing := Timing
	if m.window.NextFile {
		missing = MissingAtBank
	}
	for r := range m.records {
		if !m.consumed[r] && m.records[r].PostedOn.Equal(m.window.Date) {
			m.outcome.Findings = append(m.outcome.Findings, Finding{Type: missing, Record: &m.records[r]})
		}
	}
}

func (m *matcher) matched(i int) {
	if m.lines[i].settledOn.Equal(m.window.Date) {
		m.outcome.Matched++
	}
}

func (m *matcher) lineBreak(t BreakType, i, r int) {
	if !m.lines[i].settledOn.Equal(m.window.Date) {
		return
	}
	f := Finding{Type: t, Line: &m.lines[i]}
	if r >= 0 {
		f.Record = &m.records[r]
	}
	m.outcome.Findings = append(m.outcome.Findings, f)
}
