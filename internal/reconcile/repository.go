package reconcile

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/reconcile/store"
)

// Unresolved counts the breaks of one type still waiting on operators.
type Unresolved struct {
	Type   BreakType
	Count  int64
	Oldest time.Time
}

// Filter narrows a list of breaks; zero fields match everything.
type Filter struct {
	Status Status
	Type   BreakType
	Date   time.Time
	After  uuid.UUID
	Limit  int
}

type repository struct {
	q *store.Queries
}

func newRepository(db store.DBTX) *repository {
	return &repository{q: store.New(db)}
}

func (r *repository) WithTx(tx pgx.Tx) *repository {
	return &repository{q: r.q.WithTx(tx)}
}

// allowBatch raises the statement timeout until the transaction ends.
func (r *repository) allowBatch(ctx context.Context) error {
	if err := r.q.AllowBatchStatements(ctx); err != nil {
		return fmt.Errorf("raise statement timeout: %w", err)
	}
	return nil
}

// insertFile adds a file and its lines; false means the date already had one.
func (r *repository) insertFile(ctx context.Context, f File, lines []Line) (bool, error) {
	_, err := r.q.InsertSettlementFile(ctx, store.InsertSettlementFileParams{
		ID: f.ID, BusinessDate: f.Date, Source: string(f.Source), Sha256: f.SHA256[:],
		LineCount: int64(f.Lines), ImportedAt: f.ImportedAt,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("insert settlement file: %w", err)
	}
	rows := make([]store.InsertSettlementLinesParams, len(lines))
	for i, l := range lines {
		rows[i] = store.InsertSettlementLinesParams{
			ID: l.id, FileID: f.ID, LineNumber: int64(l.number), Raw: l.raw, BankTransactionID: l.bankID,
			Direction: string(l.direction), Reference: l.reference, Amount: l.amount.Minor(), Currency: string(l.amount.Currency()),
		}
	}
	if _, err := r.q.InsertSettlementLines(ctx, rows); err != nil {
		return false, fmt.Errorf("insert settlement lines: %w", err)
	}
	return true, nil
}

func (r *repository) file(ctx context.Context, date time.Time) (File, error) {
	row, err := r.q.GetSettlementFile(ctx, date)
	return toFile(row, err)
}

// lockFile serialises runs of a date until the transaction ends, then reads its file.
func (r *repository) lockFile(ctx context.Context, date time.Time) (File, error) {
	if err := r.q.LockBusinessDate(ctx, date); err != nil {
		return File{}, fmt.Errorf("lock business date: %w", err)
	}
	return r.file(ctx, date)
}

func (r *repository) fileDates(ctx context.Context, first, last time.Time) (map[time.Time]bool, error) {
	dates, err := r.q.SettlementFileDates(ctx, first, last)
	if err != nil {
		return nil, fmt.Errorf("read settlement file dates: %w", err)
	}
	out := make(map[time.Time]bool, len(dates))
	for _, d := range dates {
		out[d.UTC()] = true
	}
	return out, nil
}

func (r *repository) lines(ctx context.Context, first, last time.Time) ([]Line, error) {
	rows, err := r.q.SettlementLinesBetween(ctx, first, last)
	if err != nil {
		return nil, fmt.Errorf("read settlement lines: %w", err)
	}
	out := make([]Line, len(rows))
	for i, row := range rows {
		amount, err := amountOf(row.Amount, row.Currency)
		if err != nil {
			return nil, err
		}
		out[i] = Line{
			id: row.ID, number: int(row.LineNumber), raw: row.Raw, settledOn: row.BusinessDate.UTC(), bankID: row.BankTransactionID,
			direction: Direction(row.Direction), reference: row.Reference, amount: amount,
		}
	}
	return out, nil
}

// records reads deposits and settled withdrawals posted within period, dated by the calendar.
func (r *repository) records(ctx context.Context, period clock.Period, calendar clock.Calendar) ([]Record, error) {
	rows, err := r.q.SettledRecords(ctx, period.Start, period.End)
	if err != nil {
		return nil, fmt.Errorf("read settled records: %w", err)
	}
	out := make([]Record, len(rows))
	for i, row := range rows {
		amount, err := amountOf(row.Amount, row.Currency)
		if err != nil {
			return nil, err
		}
		out[i] = Record{
			ID: row.ID, Direction: Direction(row.Direction), BankID: row.BankTransactionID, Reference: row.Reference,
			Amount: amount, PostedOn: calendar.DateOf(row.PostedAt),
		}
	}
	return out, nil
}

func (r *repository) breaksOn(ctx context.Context, date time.Time) ([]Break, error) {
	rows, err := r.q.BreaksOn(ctx, date)
	if err != nil {
		return nil, fmt.Errorf("read settlement breaks: %w", err)
	}
	return toBreaks(rows)
}

func (r *repository) insertBreaks(ctx context.Context, breaks []Break) error {
	rows := make([]store.InsertBreaksParams, len(breaks))
	for i, b := range breaks {
		rows[i] = store.InsertBreaksParams{
			ID: b.id, BusinessDate: b.businessDate, SubjectID: b.subjectID, Type: string(b.kind), Status: string(b.status),
			LineID: optionalID(b.lineID), RecordID: optionalID(b.recordID), RecordDirection: optionalText(string(b.recordDirection)),
			BankAmount: optionalAmount(b.bankAmount), LedgerAmount: optionalAmount(b.ledgerAmount), Currency: string(b.currency),
			CreatedAt: b.createdAt, UpdatedAt: b.updatedAt,
		}
	}
	if _, err := r.q.InsertBreaks(ctx, rows); err != nil {
		return fmt.Errorf("insert settlement breaks: %w", err)
	}
	return nil
}

func (r *repository) updateBreak(ctx context.Context, b Break) error {
	return r.updateBreaks(ctx, []Break{b})
}

// updateBreaks sends every update in one batch and fails on the first that fails.
func (r *repository) updateBreaks(ctx context.Context, breaks []Break) error {
	if len(breaks) == 0 {
		return nil
	}
	params := make([]store.UpdateBreaksParams, len(breaks))
	for i, b := range breaks {
		params[i] = updateParams(b)
	}
	var first error
	results := r.q.UpdateBreaks(ctx, params)
	results.Exec(func(_ int, err error) {
		if err != nil && first == nil {
			first = err
		}
	})
	if err := errors.Join(first, results.Close()); err != nil {
		return fmt.Errorf("update settlement breaks: %w", err)
	}
	return nil
}

func (r *repository) breakByID(ctx context.Context, id uuid.UUID) (Break, error) {
	row, err := r.q.GetBreak(ctx, id)
	return toBreak(row, err)
}

func (r *repository) lockBreak(ctx context.Context, id uuid.UUID) (Break, error) {
	row, err := r.q.LockBreak(ctx, id)
	return toBreak(row, err)
}

func (r *repository) list(ctx context.Context, f Filter) ([]Break, error) {
	params := store.ListBreaksParams{After: f.After, RowLimit: int32(f.Limit)}
	if f.Status != "" {
		params.Status = optionalText(string(f.Status))
	}
	if f.Type != "" {
		params.Type = optionalText(string(f.Type))
	}
	if !f.Date.IsZero() {
		params.BusinessDate = &f.Date
	}
	rows, err := r.q.ListBreaks(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list settlement breaks: %w", err)
	}
	return toBreaks(rows)
}

func (r *repository) unresolved(ctx context.Context) ([]Unresolved, error) {
	rows, err := r.q.UnresolvedBreaks(ctx)
	if err != nil {
		return nil, fmt.Errorf("count unresolved breaks: %w", err)
	}
	out := make([]Unresolved, len(rows))
	for i, row := range rows {
		out[i] = Unresolved{Type: BreakType(row.Type), Count: row.Count, Oldest: row.Oldest.UTC()}
	}
	return out, nil
}

func (r *repository) staffRole(ctx context.Context, id uuid.UUID) (identity.Role, error) {
	role, err := r.q.StaffRole(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrInvalidAssignee
	}
	if err != nil {
		return "", fmt.Errorf("read staff role: %w", err)
	}
	return identity.Role(role), nil
}

func updateParams(b Break) store.UpdateBreaksParams {
	params := store.UpdateBreaksParams{
		ID: b.id, Type: string(b.kind), Status: string(b.status), LineID: optionalID(b.lineID), RecordID: optionalID(b.recordID),
		RecordDirection: optionalText(string(b.recordDirection)), BankAmount: optionalAmount(b.bankAmount),
		LedgerAmount: optionalAmount(b.ledgerAmount), AssigneeID: optionalID(b.assigneeID), Reason: optionalText(b.reason),
		ResolvedBy: optionalID(b.resolvedBy), ApprovedBy: optionalID(b.approvedBy), AdjustmentEntryID: optionalID(b.entryID),
		UpdatedAt: b.updatedAt,
	}
	if !b.resolvedAt.IsZero() {
		params.ResolvedAt = &b.resolvedAt
	}
	if a := b.adjustment; a != nil {
		amount, effect, counterpart := a.Amount.Minor(), string(a.Effect), string(a.Counterpart)
		params.AdjustmentAmount, params.AdjustmentDirection, params.AdjustmentAccount = &amount, &effect, &counterpart
	}
	return params
}

func toFile(row store.SettlementFile, err error) (File, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return File{}, ErrFileNotFound
	}
	if err != nil {
		return File{}, fmt.Errorf("read settlement file: %w", err)
	}
	f := File{
		ID: row.ID, Date: row.BusinessDate.UTC(), Source: Source(row.Source), Lines: int(row.LineCount), ImportedAt: row.ImportedAt.UTC(),
	}
	copy(f.SHA256[:], row.Sha256)
	return f, nil
}

func toBreaks(rows []store.SettlementBreak) ([]Break, error) {
	out := make([]Break, len(rows))
	for i, row := range rows {
		b, err := toBreak(row, nil)
		if err != nil {
			return nil, err
		}
		out[i] = b
	}
	return out, nil
}

func toBreak(row store.SettlementBreak, err error) (Break, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return Break{}, ErrBreakNotFound
	}
	if err != nil {
		return Break{}, fmt.Errorf("read settlement break: %w", err)
	}
	currency, err := money.ParseCurrency(row.Currency)
	if err != nil {
		return Break{}, err
	}
	b := Break{
		id: row.ID, businessDate: row.BusinessDate.UTC(), subjectID: row.SubjectID, kind: BreakType(row.Type),
		status: Status(row.Status), lineID: valueOf(row.LineID), recordID: valueOf(row.RecordID),
		recordDirection: Direction(valueOf(row.RecordDirection)), bankAmount: valueOf(row.BankAmount),
		ledgerAmount: valueOf(row.LedgerAmount), currency: currency, assigneeID: valueOf(row.AssigneeID),
		reason: valueOf(row.Reason), resolvedBy: valueOf(row.ResolvedBy), approvedBy: valueOf(row.ApprovedBy),
		entryID: valueOf(row.AdjustmentEntryID), createdAt: row.CreatedAt.UTC(), updatedAt: row.UpdatedAt.UTC(),
	}
	if row.ResolvedAt != nil {
		b.resolvedAt = row.ResolvedAt.UTC()
	}
	if row.AdjustmentAmount != nil {
		amount, err := money.New(*row.AdjustmentAmount, currency)
		if err != nil {
			return Break{}, err
		}
		b.adjustment = &Adjustment{
			Amount: amount, Effect: Effect(valueOf(row.AdjustmentDirection)), Counterpart: Counterpart(valueOf(row.AdjustmentAccount)),
		}
	}
	return b, nil
}

func amountOf(minor int64, code string) (money.Amount, error) {
	currency, err := money.ParseCurrency(code)
	if err != nil {
		return money.Amount{}, err
	}
	return money.New(minor, currency)
}

func valueOf[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

func optionalID(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

func optionalText(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func optionalAmount(minor int64) *int64 {
	if minor == 0 {
		return nil
	}
	return &minor
}
