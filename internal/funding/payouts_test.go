package funding_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/bank"
	"github.com/ndgkhoa/digital-wallet-api/internal/banksim"
	"github.com/ndgkhoa/digital-wallet-api/internal/funding"
	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
)

// requested takes 300,000 from a new customer who had 1,000,000.
func (f fixture) requested(tb testing.TB) (customer, funding.Withdrawal) {
	tb.Helper()
	c := f.customer(tb, "0901000001", 1_000_000)
	result, err := f.withdrawals.Withdraw(tb.Context(), withdraw(tb, c, 300_000, ids.New().String()))
	require.NoError(tb, err)
	return c, result.Withdrawal
}

func (f fixture) requireStatus(tb testing.TB, w funding.Withdrawal, want funding.WithdrawalStatus) {
	tb.Helper()
	var status string
	require.NoError(tb, f.db.Pool().QueryRow(tb.Context(), "SELECT status FROM withdrawals WHERE id = $1", w.ID()).Scan(&status))
	require.Equal(tb, string(want), status)
}

func TestAdvance_SettlesOnceTheBankPays(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c, w := f.requested(t)

	_, sent := f.payouts.Advance(t.Context(), w.ID())
	f.requireStatus(t, w, funding.Processing)
	f.settle(t, w, false)
	settled, err := f.payouts.Advance(t.Context(), w.ID())
	require.NoError(t, err)
	again, err := f.payouts.Advance(t.Context(), w.ID())
	require.NoError(t, err)

	require.ErrorIs(t, sent, funding.ErrPayoutProcessing)
	require.Equal(t, funding.Succeeded, settled.Status())
	require.Equal(t, funding.Succeeded, again.Status())
	require.Equal(t, int64(700_000), f.books.Balance(t, c.wallet.AccountID))
	f.requireShardsEmpty(t, ledger.WithdrawalsInFlight)
	require.Equal(t, int64(700_000), f.total(t, ledger.BankSettlement), "1,000,000 deposited, 300,000 paid out")
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM journal_entries WHERE kind = 'withdrawal_settled'"))
	f.books.RequireConsistent(t)
}

func TestAdvance_ReleasesTheMoneyWhenTheBankRefuses(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c, w := f.requested(t)
	_, sent := f.payouts.Advance(t.Context(), w.ID())
	require.ErrorIs(t, sent, funding.ErrPayoutProcessing)
	f.settle(t, w, true)

	failed, err := f.payouts.Advance(t.Context(), w.ID())

	require.NoError(t, err)
	require.Equal(t, funding.Failed, failed.Status())
	require.Equal(t, "account_closed", failed.FailureReason())
	reread, err := f.withdrawals.Get(t.Context(), c.id, w.ID())
	require.NoError(t, err)
	require.Equal(t, "account_closed", reread.FailureReason())
	require.Equal(t, int64(1_000_000), f.books.Balance(t, c.wallet.AccountID), "the hold is released")
	f.requireShardsEmpty(t, ledger.WithdrawalsInFlight)
	f.books.RequireConsistent(t)
	count, err := f.payouts.Failed(t.Context())
	require.NoError(t, err)
	require.Equal(t, int64(1), count)
}

func TestAdvance_ReleasesWhenTheBankRefusesTheRequest(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c, w := f.requested(t)
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "account does not exist", http.StatusUnprocessableEntity)
	}))
	t.Cleanup(refusing.Close)

	failed, err := f.newPayouts(t, newBankClient(t, refusing.URL)).Advance(t.Context(), w.ID())

	require.NoError(t, err)
	require.Equal(t, funding.Failed, failed.Status())
	require.Equal(t, "bank_rejected", failed.FailureReason())
	require.Equal(t, int64(1_000_000), f.books.Balance(t, c.wallet.AccountID))
}

// A timeout or 5xx is no answer: it stays processing and pays once later.
func TestAdvance_UnknownOutcomeKeepsProcessingAndPaysOnce(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		faults string
	}{
		{name: "bank down before the work", faults: "error=503"},
		{name: "reply lost after the bank recorded it", faults: "error-after=503"},
		{name: "slower than the attempt timeout", faults: "delay=3s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			c, w := f.requested(t)
			f.faults.Store(tt.faults)

			_, unknown := f.payouts.Advance(t.Context(), w.ID())
			f.requireStatus(t, w, funding.Processing)
			f.faults.Store("")
			_, sent := f.payouts.Advance(t.Context(), w.ID())
			f.settle(t, w, false)
			settled, err := f.payouts.Advance(t.Context(), w.ID())

			require.ErrorIs(t, unknown, bank.ErrUnavailable)
			require.ErrorIs(t, sent, funding.ErrPayoutProcessing)
			require.NoError(t, err)
			require.Equal(t, funding.Succeeded, settled.Status())
			require.Equal(t, int64(700_000), f.books.Balance(t, c.wallet.AccountID))
			require.Equal(t, 1, f.count(t, "SELECT count(*) FROM journal_entries WHERE kind = 'withdrawal_settled'"))
		})
	}
}

func TestAdvance_FailureMarkingItSentSendsNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c, w := f.requested(t)
	f.database.FailOn(t, "UPDATE", "withdrawals")

	_, failed := f.payouts.Advance(t.Context(), w.ID())
	_, lookup := f.bank.ByReference(w.Reference())
	f.database.Heal(t, "withdrawals")
	_, sent := f.payouts.Advance(t.Context(), w.ID())
	f.settle(t, w, false)
	settled, err := f.payouts.Advance(t.Context(), w.ID())

	require.ErrorContains(t, failed, "injected failure")
	require.ErrorIs(t, lookup, banksim.ErrNotFound, "nothing reached the bank before the withdrawal was marked sent")
	require.ErrorIs(t, sent, funding.ErrPayoutProcessing)
	require.NoError(t, err)
	require.Equal(t, funding.Succeeded, settled.Status())
	require.Equal(t, int64(700_000), f.books.Balance(t, c.wallet.AccountID))
}

func TestAdvance_FailurePostingTheOutcomeIsRetried(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c, w := f.requested(t)
	_, sent := f.payouts.Advance(t.Context(), w.ID())
	require.ErrorIs(t, sent, funding.ErrPayoutProcessing)
	f.settle(t, w, false)
	f.database.FailOn(t, "INSERT", "postings")

	_, failed := f.payouts.Advance(t.Context(), w.ID())
	f.requireStatus(t, w, funding.Processing)
	f.database.Heal(t, "postings")
	settled, err := f.payouts.Advance(t.Context(), w.ID())

	require.ErrorContains(t, failed, "injected failure")
	require.NoError(t, err)
	require.Equal(t, funding.Succeeded, settled.Status())
	require.Equal(t, int64(700_000), f.books.Balance(t, c.wallet.AccountID))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM journal_entries WHERE kind = 'withdrawal_settled'"))
	f.books.RequireConsistent(t)
}

func TestAdvance_ConcurrentCallsSettleOnce(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, w := f.requested(t)
	_, sent := f.payouts.Advance(t.Context(), w.ID())
	require.ErrorIs(t, sent, funding.ErrPayoutProcessing)
	f.settle(t, w, false)
	const callers = 8

	var wg sync.WaitGroup
	errs := make(chan error, callers)
	for range callers {
		wg.Go(func() {
			_, err := f.payouts.Advance(t.Context(), w.ID())
			errs <- err
		})
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		require.NoError(t, err)
	}
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM journal_entries WHERE kind = 'withdrawal_settled'"))
	f.books.RequireConsistent(t)
}

func TestAdvance_HoldsNoTransactionWhileTheBankIsSlow(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, w := f.requested(t)
	f.faults.Store("delay=1500ms")
	done := make(chan error, 1)

	go func() {
		_, err := f.payouts.Advance(t.Context(), w.ID())
		done <- err
	}()
	require.Eventually(t, func() bool { return f.bankCalls.Load() > 0 }, 5*time.Second, 5*time.Millisecond)
	open := f.count(t, `SELECT count(*) FROM pg_stat_activity
		WHERE datname = current_database() AND pid <> pg_backend_pid() AND xact_start IS NOT NULL`)

	require.Zero(t, open, "no transaction is open during the bank call")
	require.ErrorIs(t, <-done, funding.ErrPayoutProcessing)
}

func TestAdvance_ReportsAMissingWithdrawal(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	_, err := f.payouts.Advance(t.Context(), ids.New())

	require.ErrorIs(t, err, funding.ErrWithdrawalNotFound)
}

func TestWithdrawalsTable_RejectsIllegalTransitions(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, w := f.requested(t)
	_, sent := f.payouts.Advance(t.Context(), w.ID())
	require.ErrorIs(t, sent, funding.ErrPayoutProcessing)

	_, back := f.db.Pool().Exec(t.Context(), "UPDATE withdrawals SET status = 'pending' WHERE id = $1", w.ID())

	require.ErrorContains(t, back, "cannot go from processing to pending")
}

func TestAdvance_SendsNothingWhenTheAccountKeyIsGone(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, w := f.requested(t)
	rotated, err := funding.NewAccountCipher(map[string][]byte{"a2": bytes.Repeat([]byte{4}, 32)}, "a2", bytes.Repeat([]byte{3}, 32))
	require.NoError(t, err)
	payouts, err := funding.NewPayouts(funding.PayoutsDeps{DB: f.db, Ledger: f.ledger, Bank: newBankClient(t, f.bankURL), Accounts: rotated, Clock: f.clock})
	require.NoError(t, err)

	_, err = payouts.Advance(t.Context(), w.ID())

	require.ErrorContains(t, err, `unknown key "a1"`)
	require.Zero(t, f.bankCalls.Load(), "the bank is never called with an account we cannot read")
	f.requireStatus(t, w, funding.Processing)
}

func TestAdvance_RefusedStatusQueryKeepsTheMoneyHeld(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c, w := f.requested(t)
	_, sent := f.payouts.Advance(t.Context(), w.ID())
	require.ErrorIs(t, sent, funding.ErrPayoutProcessing)
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "bad request", http.StatusBadRequest)
	}))
	t.Cleanup(refusing.Close)

	_, err := f.newPayouts(t, newBankClient(t, refusing.URL)).Advance(t.Context(), w.ID())

	require.ErrorIs(t, err, bank.ErrUnavailable)
	require.NotErrorIs(t, err, bank.ErrRejected)
	f.requireStatus(t, w, funding.Processing)
	require.Equal(t, int64(700_000), f.books.Balance(t, c.wallet.AccountID), "the bank may have paid, so nothing is released")
}

func TestPayoutsUnsettled_CountsWhatWaitsOnTheBank(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.customer(t, "0901000001", 1_000_000)
	var sent funding.Withdrawal
	for i := range 3 {
		result, err := f.withdrawals.Withdraw(t.Context(), withdraw(t, c, 100_000, ids.New().String()))
		require.NoError(t, err)
		if i == 0 {
			sent = result.Withdrawal
		}
	}
	_, err := f.payouts.Advance(t.Context(), sent.ID())
	require.ErrorIs(t, err, funding.ErrPayoutProcessing)

	rows, err := f.payouts.Unsettled(t.Context())

	require.NoError(t, err)
	for i := range rows {
		rows[i].Oldest = rows[i].Oldest.UTC()
	}
	require.ElementsMatch(t, []funding.Unsettled{
		{Status: funding.Pending, Count: 2, Oldest: start},
		{Status: funding.Processing, Count: 1, Oldest: start},
	}, rows)
}

func TestTotalsOf_MatchesTheBankOnceSettled(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c, w := f.requested(t)
	_, err := f.deposits.Confirm(t.Context(), f.bank.Deposit(f.reference(t, c.wallet), 250_000, "VND", banksim.Faults{}).ID)
	require.NoError(t, err)
	_, sent := f.payouts.Advance(t.Context(), w.ID())
	require.ErrorIs(t, sent, funding.ErrPayoutProcessing)
	waiting, err := funding.TotalsOf(t.Context(), f.db)
	require.NoError(t, err)
	f.settle(t, w, false)
	_, err = f.payouts.Advance(t.Context(), w.ID())
	require.NoError(t, err)

	got, err := funding.TotalsOf(t.Context(), f.db)
	require.NoError(t, err)
	keys, err := funding.KeyMismatches(t.Context(), f.db)
	require.NoError(t, err)

	require.Equal(t, funding.BankTotals{Deposited: 250_000, Unsettled: 1}, waiting)
	require.Equal(t, funding.BankTotals{Deposited: 250_000, PaidOut: 300_000}, got)
	require.Equal(t, banksim.Totals{Deposited: 250_000, PaidOut: 300_000}, f.bank.Totals(), "the bank's books say the same")
	require.Equal(t, idempotency.Mismatches{}, keys)
}
