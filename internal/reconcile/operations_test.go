package reconcile_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/audit"
	"github.com/ndgkhoa/digital-wallet-api/internal/banksim"
	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/reconcile"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

// openBreak leaves one break: a deposit the bank received and the ledger never booked.
func (f fixture) openBreak(tb testing.TB) reconcile.Break {
	tb.Helper()
	c := f.customer(tb, "0901000001", 0)
	f.deposit(tb, c, 250_000, banksim.Faults{NoCallback: true}, false)
	f.clock.Advance(24 * time.Hour)
	f.fetchAndRun(tb, day)
	breaks := f.breaksOn(tb, day)
	require.Len(tb, breaks, 1)
	return breaks[0]
}

func (f fixture) proposed(tb testing.TB, b reconcile.Break, maker identity.Actor, adj reconcile.Adjustment) reconcile.Break {
	tb.Helper()
	got, err := f.service.Resolve(tb.Context(), reconcile.ResolveCommand{Actor: maker, BreakID: b.ID(), Reason: "deposit never booked", Adjustment: &adj})
	require.NoError(tb, err)
	return got
}

func (f fixture) actions(tb testing.TB, b reconcile.Break) []audit.Action {
	tb.Helper()
	records, err := f.audit.Of(tb.Context(), b.ID())
	require.NoError(tb, err)
	out := make([]audit.Action, len(records))
	for i, r := range records {
		out[i] = r.Action
	}
	return out
}

func TestAssign(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	b := f.openBreak(t)
	operator, admin := f.staff(t, identity.RoleOperator), f.staff(t, identity.RoleAdmin)

	got, err := f.service.Assign(t.Context(), reconcile.AssignCommand{Actor: operator, BreakID: b.ID(), AssigneeID: admin.UserID})

	require.NoError(t, err)
	require.Equal(t, admin.UserID, got.AssigneeID())
	require.Equal(t, reconcile.Open, got.Status())
	records, err := f.audit.Of(t.Context(), b.ID())
	require.NoError(t, err)
	require.Equal(t, []audit.Record{{
		ActorID: operator.UserID, Action: "settlement_break.assigned", SubjectID: b.ID(),
		Details: map[string]string{"assignee_id": admin.UserID.String()}, At: f.clock.Now(),
	}}, records)
}

func TestAssign_Refuses(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	b := f.openBreak(t)
	operator := f.staff(t, identity.RoleOperator)
	tests := []struct {
		name     string
		assignee func() reconcile.AssignCommand
		wantErr  error
	}{
		{name: "support staff", assignee: func() reconcile.AssignCommand {
			return reconcile.AssignCommand{Actor: operator, BreakID: b.ID(), AssigneeID: f.staff(t, identity.RoleSupport).UserID}
		}, wantErr: reconcile.ErrInvalidAssignee},
		{name: "nobody", assignee: func() reconcile.AssignCommand {
			return reconcile.AssignCommand{Actor: operator, BreakID: b.ID(), AssigneeID: ids.New()}
		}, wantErr: reconcile.ErrInvalidAssignee},
		{name: "an unknown break", assignee: func() reconcile.AssignCommand {
			return reconcile.AssignCommand{Actor: operator, BreakID: ids.New(), AssigneeID: operator.UserID}
		}, wantErr: reconcile.ErrBreakNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := f.service.Assign(t.Context(), tt.assignee())

			require.ErrorIs(t, err, tt.wantErr)
		})
	}
}

func TestResolve_WithoutMoney(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	b := f.openBreak(t)
	operator := f.staff(t, identity.RoleOperator)

	got, err := f.service.Resolve(t.Context(), reconcile.ResolveCommand{Actor: operator, BreakID: b.ID(), Reason: "bank test transaction"})
	require.NoError(t, err)
	_, again := f.service.Resolve(t.Context(), reconcile.ResolveCommand{Actor: operator, BreakID: b.ID(), Reason: "twice"})

	require.Equal(t, reconcile.Resolved, got.Status())
	require.Equal(t, "bank test transaction", got.Reason())
	require.Nil(t, got.Adjustment())
	require.ErrorIs(t, again, reconcile.ErrInvalidState)
	require.Equal(t, []audit.Action{"settlement_break.resolved"}, f.actions(t, b))
}

func TestResolve_RefusesABadReasonOrAdjustment(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	b := f.openBreak(t)
	operator := f.staff(t, identity.RoleOperator)
	tests := []struct {
		name    string
		reason  string
		adj     *reconcile.Adjustment
		wantErr error
	}{
		{name: "no reason", reason: "", wantErr: reconcile.ErrInvalidReason},
		{name: "a reason with a newline", reason: "a\nb", wantErr: reconcile.ErrInvalidReason},
		{name: "a zero amount", reason: "fee", adj: &reconcile.Adjustment{Amount: testkit.VND(t, 0), Effect: reconcile.BankHasLess, Counterpart: reconcile.ToAdjustments}, wantErr: reconcile.ErrInvalidAdjust},
		{name: "no effect", reason: "fee", adj: &reconcile.Adjustment{Amount: testkit.VND(t, 1), Counterpart: reconcile.ToAdjustments}, wantErr: reconcile.ErrInvalidAdjust},
		{name: "a customer wallet as counterpart", reason: "fee", adj: &reconcile.Adjustment{Amount: testkit.VND(t, 1), Effect: reconcile.BankHasLess, Counterpart: "wallet"}, wantErr: reconcile.ErrInvalidAdjust},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := f.service.Resolve(t.Context(), reconcile.ResolveCommand{Actor: operator, BreakID: b.ID(), Reason: tt.reason, Adjustment: tt.adj})

			require.ErrorIs(t, err, tt.wantErr)
		})
	}
	got, err := f.service.Get(t.Context(), b.ID())
	require.NoError(t, err)
	require.Equal(t, reconcile.Open, got.Status(), "nothing changed")
}

func TestApprove_PostsTheCorrectionOnce(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	b := f.openBreak(t)
	maker, checker := f.staff(t, identity.RoleOperator), f.staff(t, identity.RoleAdmin)
	adj := reconcile.Adjustment{Amount: testkit.VND(t, 250_000), Effect: reconcile.BankHasMore, Counterpart: reconcile.ToSuspense}
	pending := f.proposed(t, b, maker, adj)
	cmd := reconcile.ApproveCommand{Actor: checker, BreakID: b.ID(), IdempotencyKey: "approve-0000000001"}

	approval, err := f.service.Approve(t.Context(), cmd)
	require.NoError(t, err)
	replay, err := f.service.Approve(t.Context(), cmd)
	require.NoError(t, err)
	got := approval.Break

	require.Equal(t, reconcile.PendingApproval, pending.Status())
	require.Equal(t, reconcile.Resolved, got.Status())
	require.Equal(t, checker.UserID, got.ApprovedBy())
	require.Equal(t, maker.UserID, got.ResolvedBy())
	require.Equal(t, &adj, got.Adjustment())
	require.False(t, approval.Replayed)
	require.True(t, replay.Replayed)
	require.Equal(t, got, replay.Break, "the same key replays the result")
	require.Equal(t, int64(250_000), f.balance(t, ledger.Shard(ledger.BankSettlement, [16]byte{})), "the bank holds the deposit")
	require.Equal(t, int64(250_000), f.balance(t, ledger.Suspense), "operators still have to place it")
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM journal_entries WHERE id = $1 AND kind = 'settlement_adjustment' AND reference = $2",
		got.EntryID(), b.ID().String()))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM journal_entries WHERE kind = 'settlement_adjustment'"), "posted once")
	require.Equal(t, []audit.Action{"settlement_break.adjustment_proposed", "settlement_break.adjustment_approved"}, f.actions(t, b))
	f.books.RequireConsistent(t)
}

func TestApprove_BankHasLessCreditsTheBank(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	b := f.openBreak(t)
	maker, checker := f.staff(t, identity.RoleOperator), f.staff(t, identity.RoleOperator)
	f.proposed(t, b, maker, reconcile.Adjustment{Amount: testkit.VND(t, 1), Effect: reconcile.BankHasLess, Counterpart: reconcile.ToAdjustments})

	_, err := f.service.Approve(t.Context(), reconcile.ApproveCommand{Actor: checker, BreakID: b.ID(), IdempotencyKey: "approve-0000000001"})

	require.NoError(t, err)
	require.Equal(t, int64(-1), f.balance(t, ledger.Shard(ledger.BankSettlement, [16]byte{})))
	require.Equal(t, int64(1), f.balance(t, ledger.ReconciliationAdjustments), "the bank's fee is an expense")
	f.books.RequireConsistent(t)
}

func TestApprove_Refuses(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	b := f.openBreak(t)
	maker, checker := f.staff(t, identity.RoleOperator), f.staff(t, identity.RoleOperator)
	_, notProposed := f.service.Approve(t.Context(), reconcile.ApproveCommand{Actor: checker, BreakID: b.ID(), IdempotencyKey: "key-000000000001"})
	f.proposed(t, b, maker, reconcile.Adjustment{Amount: testkit.VND(t, 250_000), Effect: reconcile.BankHasMore, Counterpart: reconcile.ToSuspense})
	tests := []struct {
		name    string
		cmd     reconcile.ApproveCommand
		wantErr error
	}{
		{name: "by the operator who proposed it", cmd: reconcile.ApproveCommand{Actor: maker, BreakID: b.ID(), IdempotencyKey: "key-000000000002"}, wantErr: reconcile.ErrSecondOperator},
		{name: "an unknown break", cmd: reconcile.ApproveCommand{Actor: checker, BreakID: ids.New(), IdempotencyKey: "key-000000000003"}, wantErr: reconcile.ErrBreakNotFound},
		{name: "a malformed key", cmd: reconcile.ApproveCommand{Actor: checker, BreakID: b.ID(), IdempotencyKey: "a key"}, wantErr: reconcile.ErrIdempotencyKey},
		{name: "a key used for another break", cmd: reconcile.ApproveCommand{Actor: checker, BreakID: ids.New(), IdempotencyKey: "key-000000000001"}, wantErr: idempotency.ErrReused},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := f.service.Approve(t.Context(), tt.cmd)

			require.ErrorIs(t, err, tt.wantErr)
		})
	}
	require.ErrorIs(t, notProposed, reconcile.ErrInvalidState)
	got, err := f.service.Get(t.Context(), b.ID())
	require.NoError(t, err)
	require.Equal(t, reconcile.PendingApproval, got.Status(), "no refusal moved money")
	require.Zero(t, f.balance(t, ledger.Suspense))
}

func TestReject_OpensTheBreakAgain(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	b := f.openBreak(t)
	maker, checker := f.staff(t, identity.RoleOperator), f.staff(t, identity.RoleOperator)
	f.proposed(t, b, maker, reconcile.Adjustment{Amount: testkit.VND(t, 250_000), Effect: reconcile.BankHasMore, Counterpart: reconcile.ToAdjustments})

	_, own := f.service.Reject(t.Context(), reconcile.RejectCommand{Actor: maker, BreakID: b.ID(), Reason: "mine"})
	got, err := f.service.Reject(t.Context(), reconcile.RejectCommand{Actor: checker, BreakID: b.ID(), Reason: "customer money goes to suspense"})
	require.NoError(t, err)
	_, noReason := f.service.Reject(t.Context(), reconcile.RejectCommand{Actor: checker, BreakID: b.ID()})

	require.ErrorIs(t, own, reconcile.ErrSecondOperator)
	require.Equal(t, reconcile.Open, got.Status())
	require.Empty(t, got.Reason())
	require.Nil(t, got.Adjustment())
	require.ErrorIs(t, noReason, reconcile.ErrInvalidReason)
	require.Equal(t, []audit.Action{"settlement_break.adjustment_proposed", "settlement_break.adjustment_rejected"}, f.actions(t, b))
}

func TestRun_KeepsWhatOperatorsDecided(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	b := f.openBreak(t)
	maker := f.staff(t, identity.RoleOperator)
	f.proposed(t, b, maker, reconcile.Adjustment{Amount: testkit.VND(t, 250_000), Effect: reconcile.BankHasMore, Counterpart: reconcile.ToSuspense})

	summary, err := f.service.Run(t.Context(), day)

	require.NoError(t, err)
	require.Zero(t, summary.Opened+summary.Changed+summary.Cleared)
	got, err := f.service.Get(t.Context(), b.ID())
	require.NoError(t, err)
	require.Equal(t, reconcile.PendingApproval, got.Status())
}

func TestUnresolved(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	b := f.openBreak(t)

	got, err := f.service.Unresolved(t.Context())

	require.NoError(t, err)
	require.Equal(t, []reconcile.Unresolved{{Type: reconcile.MissingInLedger, Count: 1, Oldest: b.CreatedAt()}}, got)
}
