package reconcile

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/audit"
	"github.com/ndgkhoa/digital-wallet-api/internal/funding"
	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
)

// deadline is how long after its day ends a business date must be reconciled.
const deadline = 6 * time.Hour

// Source says where a settlement file came from.
type Source string

const (
	FromBank Source = "bank"
	Upload   Source = "upload"
)

// File is one imported settlement file; SHA256 makes a re-import harmless.
type File struct {
	ID         uuid.UUID
	Date       time.Time
	Source     Source
	SHA256     [sha256.Size]byte
	Lines      int
	ImportedAt time.Time
}

// Timeliness counts dates past their deadline or already in, and those in on time.
type Timeliness struct {
	Days   int64
	OnTime int64
}

// Summary is what one run of a date found.
type Summary struct {
	Date     time.Time
	Matched  int
	Breaks   map[BreakType]int
	Opened   int
	Changed  int
	Cleared  int
	NextFile bool
}

// Staff tells the role of an active user, to check who a break may be assigned to.
type Staff interface {
	ActiveRole(ctx context.Context, userID uuid.UUID) (identity.Role, error)
}

// SettlementFiles gives the day's file, or ErrFileNotFound before it exists.
type SettlementFiles interface {
	SettlementFile(ctx context.Context, date string) ([]byte, error)
}

type Deps struct {
	DB       *postgres.DB
	Ledger   *ledger.Service
	Bank     SettlementFiles
	Staff    Staff
	Audit    *audit.Log
	Keys     *idempotency.Keys
	Calendar clock.Calendar
	Clock    clock.Clock
}

// Service matches settlement files to the ledger and tracks the breaks.
type Service struct {
	deps Deps
	repo *repository
}

func NewService(deps Deps) (*Service, error) {
	if deps.DB == nil || deps.Ledger == nil || deps.Bank == nil || deps.Staff == nil || deps.Audit == nil || deps.Keys == nil ||
		deps.Calendar.Location() == nil || deps.Clock == nil {
		return nil, errors.New("reconciliation needs a database, the ledger, the bank, staff, the audit log, idempotency keys, a calendar and a clock")
	}
	return &Service{deps: deps, repo: newRepository(deps.DB.Pool())}, nil
}

// Import stores a finished date's file once; the same bytes return the first.
func (s *Service) Import(ctx context.Context, date time.Time, source Source, data []byte) (File, error) {
	if err := s.finished(date); err != nil {
		return File{}, err
	}
	lines, err := ParseFile(date, data)
	if err != nil {
		return File{}, err
	}
	for i := range lines {
		lines[i].id = ids.New()
	}
	f := File{ID: ids.New(), Date: date, Source: source, SHA256: sha256.Sum256(data), Lines: len(lines), ImportedAt: s.deps.Clock.Now()}
	stored, err := postgres.InTxValue(ctx, s.deps.DB, func(tx pgx.Tx) (File, error) {
		return s.importLocked(ctx, tx, f, lines)
	})
	if err != nil {
		return File{}, fmt.Errorf("import settlement file of %s: %w", date.Format(time.DateOnly), err)
	}
	return stored, nil
}

// Fetch imports the bank's file for a date unless one is already in.
func (s *Service) Fetch(ctx context.Context, date time.Time) (File, error) {
	if f, err := s.repo.file(ctx, date); !errors.Is(err, ErrFileNotFound) {
		return f, err
	}
	if err := s.finished(date); err != nil {
		return File{}, err
	}
	data, err := s.deps.Bank.SettlementFile(ctx, date.Format(time.DateOnly))
	if errors.Is(err, ErrFileNotFound) {
		return File{}, fmt.Errorf("bank has no file for %s yet: %w", date.Format(time.DateOnly), ErrFileNotFound)
	}
	if err != nil {
		return File{}, fmt.Errorf("download settlement file of %s: %w", date.Format(time.DateOnly), err)
	}
	return s.Import(ctx, date, FromBank, data)
}

// Run writes a date's breaks; a rerun changes them only if the inputs did.
func (s *Service) Run(ctx context.Context, date time.Time) (Summary, error) {
	summary, err := postgres.InTxValue(ctx, s.deps.DB, func(tx pgx.Tx) (Summary, error) {
		return s.runLocked(ctx, tx, date)
	})
	if err != nil {
		return Summary{}, fmt.Errorf("reconcile %s: %w", date.Format(time.DateOnly), err)
	}
	return summary, nil
}

// Daily runs the last finished day and reruns the day before it.
func (s *Service) Daily(ctx context.Context) ([]Summary, error) {
	yesterday := s.deps.Calendar.DateOf(s.deps.Clock.Now()).AddDate(0, 0, -1)
	dates := []time.Time{yesterday.AddDate(0, 0, -1), yesterday}
	for _, date := range dates {
		if _, err := s.Fetch(ctx, date); err != nil {
			return nil, err
		}
	}
	summaries := make([]Summary, 0, len(dates))
	for _, date := range dates {
		summary, err := s.Run(ctx, date)
		if err != nil {
			return nil, err
		}
		summaries = append(summaries, summary)
	}
	return summaries, nil
}

// Timeliness counts from the first file on; a date with no file is late once due.
func (s *Service) Timeliness(ctx context.Context) (Timeliness, error) {
	imports, err := s.repo.fileImports(ctx)
	if err != nil || len(imports) == 0 {
		return Timeliness{}, err
	}
	now := s.deps.Clock.Now()
	in := make(map[string]time.Time, len(imports))
	for _, f := range imports {
		in[f.date.Format(time.DateOnly)] = f.importedAt
	}
	var t Timeliness
	for date := imports[0].date; ; date = date.AddDate(0, 0, 1) {
		due := s.deps.Calendar.DayOn(date).End.Add(deadline)
		importedAt, ok := in[date.Format(time.DateOnly)]
		// A file comes only after its day, so no missing date waits before it.
		if !ok && now.Before(due) {
			return t, nil
		}
		t.Days++
		if ok && !importedAt.After(due) {
			t.OnTime++
		}
	}
}

// Unresolved is what operators watch: an old break is unexplained money.
func (s *Service) Unresolved(ctx context.Context) ([]Unresolved, error) {
	return s.repo.unresolved(ctx)
}

func (s *Service) importLocked(ctx context.Context, tx pgx.Tx, f File, lines []Line) (File, error) {
	repo := s.repo.WithTx(tx)
	if err := repo.allowBatch(ctx); err != nil {
		return File{}, err
	}
	inserted, err := repo.insertFile(ctx, f, lines)
	if err != nil {
		return File{}, err
	}
	if !inserted {
		existing, err := repo.file(ctx, f.Date)
		if err != nil {
			return File{}, err
		}
		if existing.SHA256 != f.SHA256 {
			return File{}, ErrFileConflict
		}
		return existing, nil
	}
	return f, s.deps.Audit.Write(ctx, tx, audit.Record{
		Action: "settlement_file.imported", SubjectID: f.ID,
		Details: map[string]string{"business_date": f.Date.Format(time.DateOnly), "source": string(f.Source), "lines": strconv.Itoa(f.Lines)},
	})
}

// runLocked holds the date's file row, so runs of a date never overlap.
func (s *Service) runLocked(ctx context.Context, tx pgx.Tx, date time.Time) (Summary, error) {
	repo := s.repo.WithTx(tx)
	if err := repo.allowBatch(ctx); err != nil {
		return Summary{}, err
	}
	if _, err := repo.lockFile(ctx, date); err != nil {
		return Summary{}, err
	}
	first, last := date.AddDate(0, 0, -1), date.AddDate(0, 0, 1)
	files, err := repo.fileDates(ctx, first, last)
	if err != nil {
		return Summary{}, err
	}
	lines, err := repo.lines(ctx, first, last)
	if err != nil {
		return Summary{}, err
	}
	period := clock.Period{Start: s.deps.Calendar.DayOn(first).Start, End: s.deps.Calendar.DayOn(last).End}
	records, err := s.records(ctx, tx, period)
	if err != nil {
		return Summary{}, err
	}
	outcome := Match(Window{Date: date, Lines: lines, Records: records, NextFile: files[last]})
	existing, err := repo.breaksOn(ctx, date)
	if err != nil {
		return Summary{}, err
	}
	plan := s.plan(date, outcome, existing)
	if err := repo.insertBreaks(ctx, plan.opened); err != nil {
		return Summary{}, err
	}
	if err := repo.updateBreaks(ctx, plan.updated); err != nil {
		return Summary{}, err
	}
	plan.summary.NextFile = files[last]
	return plan.summary, nil
}

// runPlan is what a run writes: new breaks and changed or cleared ones.
type runPlan struct {
	opened  []Break
	updated []Break
	summary Summary
}

func (s *Service) plan(date time.Time, outcome Outcome, existing []Break) runPlan {
	now := s.deps.Clock.Now()
	bySubject := make(map[uuid.UUID]*Break, len(existing))
	for i := range existing {
		bySubject[existing[i].subjectID] = &existing[i]
	}
	p := runPlan{summary: Summary{Date: date, Matched: outcome.Matched, Breaks: map[BreakType]int{}}}
	seen := make(map[uuid.UUID]bool, len(outcome.Findings))
	for _, f := range outcome.Findings {
		p.summary.Breaks[f.Type]++
		b := newBreak(ids.New(), date, f, now)
		seen[b.subjectID] = true
		old, ok := bySubject[b.subjectID]
		switch {
		case !ok:
			p.opened = append(p.opened, b)
			p.summary.Opened++
		case old.refresh(f, now):
			p.updated = append(p.updated, *old)
			p.summary.Changed++
		}
	}
	for i := range existing {
		if !seen[existing[i].subjectID] && existing[i].clear(now) {
			p.updated = append(p.updated, existing[i])
			p.summary.Cleared++
		}
	}
	return p
}

// finished refuses a date that has not ended: its file cannot be final.
func (s *Service) finished(date time.Time) error {
	if s.deps.Clock.Now().Before(s.deps.Calendar.DayOn(date).End) {
		return ErrDateNotFinished
	}
	return nil
}

// records are funding's settled money in period, dated by the calendar.
func (s *Service) records(ctx context.Context, tx pgx.Tx, period clock.Period) ([]Record, error) {
	settled, err := funding.Settled(ctx, tx, period.Start, period.End)
	if err != nil {
		return nil, err
	}
	out := make([]Record, len(settled))
	for i, r := range settled {
		direction := Deposit
		if r.Payout {
			direction = Payout
		}
		out[i] = Record{
			ID: r.ID, Direction: direction, BankID: r.BankTransactionID, Reference: r.Reference,
			Amount: r.Amount, PostedOn: s.deps.Calendar.DateOf(r.PostedAt),
		}
	}
	return out, nil
}
