package reconcile_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/bank"
	"github.com/ndgkhoa/digital-wallet-api/internal/banksim"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/reconcile"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

func TestFetch_BankDownImportsNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.clock.Advance(24 * time.Hour)
	f.faults.Store("error=503")

	_, err := f.service.Fetch(t.Context(), day)
	_, daily := f.service.Daily(t.Context())

	require.ErrorIs(t, err, bank.ErrUnavailable)
	require.ErrorIs(t, daily, bank.ErrUnavailable)
	require.Zero(t, f.count(t, "SELECT count(*) FROM settlement_files"))
}

// TestFailure_LeavesNothingHalfWritten breaks one table at a time; each step is all or nothing.
func TestFailure_LeavesNothingHalfWritten(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		kind  string
		table string
		stage stage
		count string
	}{
		{
			name: "lines of an import", kind: "INSERT", table: "settlement_lines", stage: fetch,
			count: "SELECT count(*) FROM settlement_files",
		},
		{
			name: "the audit record of an import", kind: "INSERT", table: "audit_records", stage: fetch,
			count: "SELECT count(*) FROM settlement_files",
		},
		{
			name: "the breaks of a run", kind: "INSERT", table: "settlement_breaks", stage: run,
			count: "SELECT count(*) FROM settlement_breaks",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			c := f.customer(t, "0901000001", 0)
			f.deposit(t, c, 100_000, banksim.Faults{NoCallback: true}, false)
			f.clock.Advance(24 * time.Hour)
			if tt.stage == run {
				_, err := f.service.Fetch(t.Context(), day)
				require.NoError(t, err)
			}
			f.database.FailOn(t, tt.kind, tt.table)

			err := f.do(t, tt.stage)

			require.ErrorContains(t, err, "injected failure")
			require.Zero(t, f.count(t, tt.count))
			f.database.Heal(t, tt.table)
			require.NoError(t, f.do(t, tt.stage), "the same step works once the table does")
		})
	}
}

// stage is the part of a day's reconciliation a failure test breaks.
type stage string

const (
	fetch stage = "fetch"
	run   stage = "run"
)

func (f fixture) do(tb testing.TB, s stage) error {
	tb.Helper()
	if s == run {
		_, err := f.service.Run(tb.Context(), day)
		return err
	}
	_, err := f.service.Fetch(tb.Context(), day)
	return err
}

func TestOperations_RollBackWhenTheAuditRecordCannotBeWritten(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	b := f.openBreak(t)
	maker, checker := f.staff(t, identity.RoleOperator), f.staff(t, identity.RoleOperator)
	f.proposed(t, b, maker, reconcile.Adjustment{Amount: testkit.VND(t, 100_000), Effect: reconcile.BankHasMore, Counterpart: reconcile.ToSuspense})
	f.database.FailOn(t, "INSERT", "audit_records")
	key := ids.New().String()

	_, err := f.service.Approve(t.Context(), reconcile.ApproveCommand{Actor: checker, BreakID: b.ID(), IdempotencyKey: key})
	require.ErrorContains(t, err, "injected failure")
	f.database.Heal(t, "audit_records")
	approval, retried := f.service.Approve(t.Context(), reconcile.ApproveCommand{Actor: checker, BreakID: b.ID(), IdempotencyKey: key})

	require.NoError(t, retried, "the failed attempt released its key")
	require.False(t, approval.Replayed)
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM journal_entries WHERE kind = 'settlement_adjustment'"))
	f.books.RequireConsistent(t)
}

func TestNewService_Rejects(t *testing.T) {
	t.Parallel()

	_, err := reconcile.NewService(reconcile.Deps{})

	require.ErrorContains(t, err, "reconciliation needs")
}
