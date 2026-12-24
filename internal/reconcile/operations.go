package reconcile

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/audit"
	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
)

// adjustmentKind is the journal entry kind of an approved correction; its reference is the break's ID.
const adjustmentKind = "settlement_adjustment"

var idempotencyKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)

type AssignCommand struct {
	Actor      identity.Actor
	BreakID    uuid.UUID
	AssigneeID uuid.UUID
}

// ResolveCommand explains a break; with an Adjustment it waits for a second operator.
type ResolveCommand struct {
	Actor      identity.Actor
	BreakID    uuid.UUID
	Reason     string
	Adjustment *Adjustment
}

type ApproveCommand struct {
	Actor          identity.Actor
	BreakID        uuid.UUID
	IdempotencyKey string
}

// Approval is an approved break; Replayed means the key had answered before.
type Approval struct {
	Break    Break
	Replayed bool
}

type RejectCommand struct {
	Actor   identity.Actor
	BreakID uuid.UUID
	Reason  string
}

func (s *Service) Get(ctx context.Context, id uuid.UUID) (Break, error) {
	return s.repo.breakByID(ctx, id)
}

// List pages through breaks in ID order.
func (s *Service) List(ctx context.Context, f Filter) ([]Break, error) {
	return s.repo.list(ctx, f)
}

// Assign gives a break to an active operator or admin.
func (s *Service) Assign(ctx context.Context, cmd AssignCommand) (Break, error) {
	role, err := s.deps.Staff.ActiveRole(ctx, cmd.AssigneeID)
	if errors.Is(err, identity.ErrUserNotFound) {
		return Break{}, ErrInvalidAssignee
	}
	if err != nil {
		return Break{}, err
	}
	if role != identity.RoleOperator && role != identity.RoleAdmin {
		return Break{}, ErrInvalidAssignee
	}
	return s.change(ctx, cmd.Actor, cmd.BreakID, "settlement_break.assigned",
		map[string]string{"assignee_id": cmd.AssigneeID.String()},
		func(b *Break) error { return b.assign(cmd.AssigneeID, s.deps.Clock.Now()) })
}

// Resolve explains a break; a correction it proposes moves no money until approved.
func (s *Service) Resolve(ctx context.Context, cmd ResolveCommand) (Break, error) {
	action, details := audit.Action("settlement_break.resolved"), map[string]string{"reason": cmd.Reason}
	if a := cmd.Adjustment; a != nil {
		action = "settlement_break.adjustment_proposed"
		details["amount"], details["effect"], details["counterpart"] = strconv.FormatInt(a.Amount.Minor(), 10), string(a.Effect), string(a.Counterpart)
	}
	return s.change(ctx, cmd.Actor, cmd.BreakID, action, details,
		func(b *Break) error { return b.resolve(cmd.Actor, cmd.Reason, cmd.Adjustment, s.deps.Clock.Now()) })
}

// Reject sends a proposed correction back to open; the reason goes to the audit log.
func (s *Service) Reject(ctx context.Context, cmd RejectCommand) (Break, error) {
	if err := validReason(cmd.Reason); err != nil {
		return Break{}, err
	}
	return s.change(ctx, cmd.Actor, cmd.BreakID, "settlement_break.adjustment_rejected",
		map[string]string{"reason": cmd.Reason},
		func(b *Break) error { return b.reject(cmd.Actor, s.deps.Clock.Now()) })
}

// Approve posts a proposed correction as a second operator. A retry with the same key returns the break;
// a refusal is not stored, because the break's status gives the same refusal again.
func (s *Service) Approve(ctx context.Context, cmd ApproveCommand) (Approval, error) {
	if !idempotencyKeyPattern.MatchString(cmd.IdempotencyKey) {
		return Approval{}, ErrIdempotencyKey
	}
	claim, err := s.deps.Keys.Claim(ctx, idempotency.Request{
		UserID: cmd.Actor.UserID, Key: cmd.IdempotencyKey, Operation: "settlement_break_approve", Fingerprint: sha256.Sum256(cmd.BreakID[:]),
	})
	if err != nil {
		return Approval{}, err
	}
	if claim.Replay != nil {
		b, err := s.repo.breakByID(ctx, cmd.BreakID)
		return Approval{Break: b, Replayed: true}, err
	}
	b, err := s.approve(ctx, cmd, *claim.Lease)
	if err != nil {
		return Approval{}, errors.Join(fmt.Errorf("approve settlement break %s: %w", cmd.BreakID, err),
			s.deps.Keys.Release(context.WithoutCancel(ctx), *claim.Lease))
	}
	return Approval{Break: b}, nil
}

// approve reads the accounts first, so the transaction never waits for a second connection.
func (s *Service) approve(ctx context.Context, cmd ApproveCommand, lease idempotency.Lease) (Break, error) {
	loaded, err := s.repo.breakByID(ctx, cmd.BreakID)
	if err != nil {
		return Break{}, err
	}
	accounts, err := s.adjustmentAccounts(ctx, loaded)
	if err != nil {
		return Break{}, err
	}
	var b Break
	err = s.deps.DB.InTx(ctx, func(tx pgx.Tx) error {
		var approveErr error
		b, approveErr = s.approveLocked(ctx, tx, cmd, lease, accounts)
		return approveErr
	})
	return b, err
}

// adjustmentAccounts are bank_settlement and both counterparts, since the proposal may change before the lock.
type adjustmentAccounts struct {
	settlement   uuid.UUID
	counterparts map[Counterpart]uuid.UUID
}

func (s *Service) adjustmentAccounts(ctx context.Context, b Break) (adjustmentAccounts, error) {
	// A correction uses the first shard, as a deposit that matches no wallet does.
	settlement, err := s.deps.Ledger.SystemAccountID(ctx, ledger.Shard(ledger.BankSettlement, uuid.Nil), b.currency)
	if err != nil {
		return adjustmentAccounts{}, err
	}
	accounts := adjustmentAccounts{settlement: settlement, counterparts: map[Counterpart]uuid.UUID{}}
	for _, counterpart := range []Counterpart{ToSuspense, ToAdjustments} {
		id, err := s.deps.Ledger.SystemAccountID(ctx, ledger.SystemAccount(counterpart), b.currency)
		if err != nil {
			return adjustmentAccounts{}, err
		}
		accounts.counterparts[counterpart] = id
	}
	return accounts, nil
}

func (s *Service) approveLocked(ctx context.Context, tx pgx.Tx, cmd ApproveCommand, lease idempotency.Lease, accounts adjustmentAccounts) (Break, error) {
	repo := s.repo.WithTx(tx)
	b, err := repo.lockBreak(ctx, cmd.BreakID)
	if err != nil {
		return Break{}, err
	}
	if b.status != PendingApproval || b.adjustment == nil {
		return Break{}, ErrInvalidState
	}
	settlement, counterpart := accounts.settlement, accounts.counterparts[b.adjustment.Counterpart]
	debit, credit := settlement, counterpart
	if b.adjustment.Effect == BankHasLess {
		debit, credit = counterpart, settlement
	}
	entry, err := ledger.NewEntry(ids.New(), adjustmentKind, b.id.String(),
		ledger.Debit(debit, b.adjustment.Amount), ledger.Credit(credit, b.adjustment.Amount))
	if err != nil {
		return Break{}, err
	}
	if err := b.approve(cmd.Actor, entry.ID(), s.deps.Clock.Now()); err != nil {
		return Break{}, err
	}
	if _, err := s.deps.Ledger.Post(ctx, tx, entry); err != nil {
		return Break{}, err
	}
	if err := repo.updateBreak(ctx, b); err != nil {
		return Break{}, err
	}
	err = s.deps.Audit.Write(ctx, tx, audit.Record{
		ActorID: cmd.Actor.UserID, Action: "settlement_break.adjustment_approved", SubjectID: b.id,
		Details: map[string]string{"entry_id": entry.ID().String()},
	})
	if err != nil {
		return Break{}, err
	}
	return b, s.deps.Keys.Finish(ctx, tx, lease, idempotency.Outcome{ResultID: b.id})
}

// change applies one operator action under the break's row lock and audits it in the same transaction.
func (s *Service) change(ctx context.Context, actor identity.Actor, id uuid.UUID, action audit.Action, details map[string]string, apply func(*Break) error) (Break, error) {
	var b Break
	err := s.deps.DB.InTx(ctx, func(tx pgx.Tx) error {
		repo := s.repo.WithTx(tx)
		var err error
		if b, err = repo.lockBreak(ctx, id); err != nil {
			return err
		}
		if err := apply(&b); err != nil {
			return err
		}
		if err := repo.updateBreak(ctx, b); err != nil {
			return err
		}
		return s.deps.Audit.Write(ctx, tx, audit.Record{ActorID: actor.UserID, Action: action, SubjectID: b.id, Details: details})
	})
	if err != nil {
		return Break{}, fmt.Errorf("%s %s: %w", action, id, err)
	}
	return b, nil
}
