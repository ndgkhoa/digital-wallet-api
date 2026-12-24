package reconcile_test

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/reconcile"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

func TestApprove_TwoOperatorsAtOnceOnePosts(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	b := f.openBreak(t)
	f.proposed(t, b, f.staff(t, identity.RoleOperator), reconcile.Adjustment{Amount: testkit.VND(t, 250_000), Effect: reconcile.BankHasMore, Counterpart: reconcile.ToSuspense})
	checkers := []identity.Actor{f.staff(t, identity.RoleOperator), f.staff(t, identity.RoleAdmin)}

	errs := make([]error, len(checkers))
	var wg sync.WaitGroup
	for i, checker := range checkers {
		wg.Go(func() {
			_, errs[i] = f.service.Approve(t.Context(), reconcile.ApproveCommand{
				Actor: checker, BreakID: b.ID(), IdempotencyKey: fmt.Sprintf("approve-at-once-%04d", i),
			})
		})
	}
	wg.Wait()

	succeeded := 0
	for _, err := range errs {
		if err == nil {
			succeeded++
			continue
		}
		require.ErrorIs(t, err, reconcile.ErrInvalidState)
	}
	require.Equal(t, 1, succeeded)
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM journal_entries WHERE kind = 'settlement_adjustment'"))
	f.books.RequireConsistent(t)
}

func TestRun_RunsOfOneDayAtOnceWriteItsBreaksOnce(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.clock.Advance(24 * time.Hour)
	var rows strings.Builder
	rows.WriteString(reconcile.Header + "\n")
	for i := range 5_000 {
		fmt.Fprintf(&rows, "2026-12-21,DP%06d,deposit,DEP-ABCDEFGHIJ,%d,VND\n", i, 1_000+i)
	}
	_, err := f.service.Import(t.Context(), day, reconcile.FromBank, []byte(rows.String()))
	require.NoError(t, err)

	errs := make([]error, 3)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() { _, errs[i] = f.service.Run(t.Context(), day) })
	}
	wg.Wait()

	for _, err := range errs {
		require.NoError(t, err)
	}
	require.Equal(t, 5_000, f.count(t, "SELECT count(*) FROM settlement_breaks"), "one break per line, however many runs")
}
