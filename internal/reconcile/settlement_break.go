package reconcile

import (
	"slices"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
)

const (
	maxReason = 500
	// clearedReason is what the system writes when a later run no longer finds the break.
	clearedReason = "cleared: a later run matched it"
)

// Status is where a break is in its resolution.
type Status string

const (
	Open            Status = "open"
	PendingApproval Status = "pending_approval"
	Resolved        Status = "resolved"
)

// Effect says which way the bank differs from our books, so the correction moves money the right way.
type Effect string

const (
	// BankHasMore means the bank holds more than bank_settlement shows: the correction debits it.
	BankHasMore Effect = "bank_has_more"
	// BankHasLess means the bank holds less than bank_settlement shows: the correction credits it.
	BankHasLess Effect = "bank_has_less"
)

// Counterpart is where a correction's other side goes.
type Counterpart string

const (
	// ToSuspense holds customer money that operators still have to place, like a deposit we never booked.
	ToSuspense Counterpart = "suspense"
	// ToAdjustments takes money that is no one's, like a bank fee.
	ToAdjustments Counterpart = "reconciliation_adjustments"
)

// Adjustment is a correcting entry an operator proposes and a second operator approves.
type Adjustment struct {
	Amount      money.Amount
	Effect      Effect
	Counterpart Counterpart
}

// Break is a difference between the bank's file and the ledger, until an operator explains it.
type Break struct {
	id              uuid.UUID
	businessDate    time.Time
	subjectID       uuid.UUID
	kind            BreakType
	status          Status
	lineID          uuid.UUID
	recordID        uuid.UUID
	recordDirection Direction
	bankAmount      int64
	ledgerAmount    int64
	currency        money.Currency
	assigneeID      uuid.UUID
	reason          string
	resolvedBy      uuid.UUID
	adjustment      *Adjustment
	approvedBy      uuid.UUID
	entryID         uuid.UUID
	createdAt       time.Time
	updatedAt       time.Time
	resolvedAt      time.Time
}

// transitions lists every move a break may make; the database checks the same table.
var transitions = map[Status][]Status{
	Open:            {PendingApproval, Resolved},
	PendingApproval: {Resolved, Open},
}

// Validate refuses an adjustment that could not post.
func (a Adjustment) Validate() error {
	if !a.Amount.IsPositive() || (a.Effect != BankHasMore && a.Effect != BankHasLess) ||
		(a.Counterpart != ToSuspense && a.Counterpart != ToAdjustments) {
		return ErrInvalidAdjust
	}
	return nil
}

func (b Break) ID() uuid.UUID              { return b.id }
func (b Break) BusinessDate() time.Time    { return b.businessDate }
func (b Break) Type() BreakType            { return b.kind }
func (b Break) Status() Status             { return b.status }
func (b Break) LineID() uuid.UUID          { return b.lineID }
func (b Break) RecordID() uuid.UUID        { return b.recordID }
func (b Break) RecordDirection() Direction { return b.recordDirection }
func (b Break) BankAmount() int64          { return b.bankAmount }
func (b Break) LedgerAmount() int64        { return b.ledgerAmount }
func (b Break) Currency() money.Currency   { return b.currency }
func (b Break) AssigneeID() uuid.UUID      { return b.assigneeID }
func (b Break) Reason() string             { return b.reason }
func (b Break) ResolvedBy() uuid.UUID      { return b.resolvedBy }
func (b Break) Adjustment() *Adjustment    { return b.adjustment }
func (b Break) ApprovedBy() uuid.UUID      { return b.approvedBy }
func (b Break) EntryID() uuid.UUID         { return b.entryID }
func (b Break) CreatedAt() time.Time       { return b.createdAt }
func (b Break) UpdatedAt() time.Time       { return b.updatedAt }
func (b Break) ResolvedAt() time.Time      { return b.resolvedAt }

func (s Status) Valid() bool {
	return s == Open || s == PendingApproval || s == Resolved
}

// newBreak opens a break for a finding; its subject is the line or record that owns it.
func newBreak(id uuid.UUID, date time.Time, f Finding, at time.Time) Break {
	b := Break{id: id, businessDate: date, status: Open, createdAt: at}
	b.describe(f, at)
	b.subjectID = b.recordID
	if f.Type.OwnedByLine() {
		b.subjectID = b.lineID
	}
	return b
}

// refresh follows a rerun while the break is open, as when a timing break becomes missing at the bank.
func (b *Break) refresh(f Finding, at time.Time) bool {
	before := *b
	b.describe(f, at)
	if b.status != Open || (b.kind == before.kind && b.lineID == before.lineID && b.recordID == before.recordID &&
		b.bankAmount == before.bankAmount && b.ledgerAmount == before.ledgerAmount) {
		*b = before
		return false
	}
	return true
}

// clear ends an open break that a later run no longer finds; nobody needs to act on it.
func (b *Break) clear(at time.Time) bool {
	if b.status != Open {
		return false
	}
	b.status, b.reason, b.updatedAt, b.resolvedAt = Resolved, clearedReason, at, at
	return true
}

// assign names who works on the break; it can change hands until it is resolved.
func (b *Break) assign(assignee uuid.UUID, at time.Time) error {
	if b.status == Resolved {
		return ErrInvalidState
	}
	b.assigneeID, b.updatedAt = assignee, at
	return nil
}

// resolve explains an open break; with a correction it waits for a second operator.
func (b *Break) resolve(actor identity.Actor, reason string, adj *Adjustment, at time.Time) error {
	if err := validReason(reason); err != nil {
		return err
	}
	if adj != nil {
		if err := adj.Validate(); err != nil {
			return err
		}
		if adj.Amount.Currency() != b.currency {
			return ErrInvalidAdjust
		}
	}
	next := Resolved
	if adj != nil {
		next = PendingApproval
	}
	if err := b.transition(next, at); err != nil {
		return err
	}
	b.reason, b.resolvedBy, b.adjustment = reason, actor.UserID, adj
	if next == Resolved {
		b.resolvedAt = at
	}
	return nil
}

// approve is the second operator's yes; the correction posts as entryID.
func (b *Break) approve(actor identity.Actor, entryID uuid.UUID, at time.Time) error {
	if b.status != PendingApproval {
		return ErrInvalidState
	}
	if actor.UserID == b.resolvedBy {
		return ErrSecondOperator
	}
	if err := b.transition(Resolved, at); err != nil {
		return err
	}
	b.approvedBy, b.entryID, b.resolvedAt = actor.UserID, entryID, at
	return nil
}

// reject sends a proposed correction back, so the break is open again.
func (b *Break) reject(actor identity.Actor, at time.Time) error {
	if b.status != PendingApproval {
		return ErrInvalidState
	}
	if actor.UserID == b.resolvedBy {
		return ErrSecondOperator
	}
	if err := b.transition(Open, at); err != nil {
		return err
	}
	b.reason, b.resolvedBy, b.adjustment = "", uuid.Nil, nil
	return nil
}

func (b *Break) transition(to Status, at time.Time) error {
	if !slices.Contains(transitions[b.status], to) {
		return ErrInvalidState
	}
	b.status, b.updatedAt = to, at
	return nil
}

// describe copies what the finding says: the type, the line, the record and both amounts.
func (b *Break) describe(f Finding, at time.Time) {
	b.kind, b.updatedAt = f.Type, at
	b.lineID, b.bankAmount, b.recordID, b.recordDirection, b.ledgerAmount = uuid.Nil, 0, uuid.Nil, "", 0
	if f.Line != nil {
		b.lineID, b.bankAmount, b.currency = f.Line.id, f.Line.amount.Minor(), f.Line.amount.Currency()
	}
	if f.Record != nil {
		b.recordID, b.recordDirection = f.Record.ID, f.Record.Direction
		b.ledgerAmount, b.currency = f.Record.Amount.Minor(), f.Record.Amount.Currency()
	}
}

func validReason(reason string) error {
	if reason == "" || utf8.RuneCountInString(reason) > maxReason || !utf8.ValidString(reason) ||
		containsControl(reason) {
		return ErrInvalidReason
	}
	return nil
}

func containsControl(s string) bool {
	for _, r := range s {
		if isControl(r) {
			return true
		}
	}
	return false
}
