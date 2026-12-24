package jobs_test

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/funding"
	"github.com/ndgkhoa/digital-wallet-api/internal/jobs"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

// payouts stands in for the bank and the ledger with one answer.
type payouts struct{ answer error }

func (p payouts) Advance(context.Context, uuid.UUID) (funding.Withdrawal, error) {
	return funding.Withdrawal{}, p.answer
}

func TestWithdrawalWorkers_FinishOnlyOnAFinalOutcome(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		insert    func(events *jobs.Events, ctx context.Context, tx pgx.Tx, id uuid.UUID) error
		answer    error
		wantEvent river.EventKind
		wantDelay uint64
	}{
		{name: "requested and settled", insert: (*jobs.Events).WithdrawalRequested, wantEvent: river.EventKindJobCompleted},
		{name: "reported and settled", insert: (*jobs.Events).WithdrawalReported, wantEvent: river.EventKindJobCompleted, wantDelay: 1},
		{name: "reported, bank still processing", insert: (*jobs.Events).WithdrawalReported, answer: funding.ErrPayoutProcessing, wantEvent: river.EventKindJobSnoozed},
		{name: "bank still processing", insert: (*jobs.Events).WithdrawalRequested, answer: funding.ErrPayoutProcessing, wantEvent: river.EventKindJobSnoozed},
		{name: "bank down", insert: (*jobs.Events).WithdrawalRequested, answer: funding.ErrBankUnavailable, wantEvent: river.EventKindJobFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			db := testkit.Postgres(t).Connect(t)
			delays := jobs.NewDelays()
			client, err := jobs.NewClient(db.Pool(), slog.New(slog.DiscardHandler),
				jobs.Config{Concurrency: 1, SoftStopTimeout: time.Second}, jobs.Workers{Payouts: payouts{answer: tt.answer}, Delays: delays})
			require.NoError(t, err)
			events, cancel := client.Subscribe(tt.wantEvent)
			defer cancel()
			require.NoError(t, db.InTx(t.Context(), func(tx pgx.Tx) error {
				return tt.insert(jobs.NewEvents(client), t.Context(), tx, ids.New())
			}))

			require.NoError(t, client.Start(t.Context()))
			t.Cleanup(func() { _ = client.Stop(context.WithoutCancel(t.Context())) })

			select {
			case got := <-events:
				require.Contains(t, []string{"withdrawal.requested", "withdrawal.reported"}, got.Job.Kind)
			case <-time.After(10 * time.Second):
				t.Fatal("the job was not worked")
			}
			require.Equal(t, tt.wantDelay, observations(t, delays.Withdrawal), "only a reported withdrawal that settles is measured")
		})
	}
}

func TestJobLog_NamesTheOutcomeAtItsLevel(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		workers   jobs.Workers
		insert    func(events *jobs.Events, ctx context.Context, tx pgx.Tx) error
		wantEvent river.EventKind
		wantLine  string
	}{
		{
			name:    "bank still processing",
			workers: jobs.Workers{Payouts: payouts{answer: funding.ErrPayoutProcessing}},
			insert: func(events *jobs.Events, ctx context.Context, tx pgx.Tx) error {
				return events.WithdrawalRequested(ctx, tx, ids.New())
			},
			wantEvent: river.EventKindJobSnoozed,
			wantLine:  `"level":"INFO","msg":"job finished","job.kind":"withdrawal.requested"`,
		},
		{
			name:    "bank denies the deposit",
			workers: jobs.Workers{Deposits: confirmer{"DP1": funding.ErrNotADeposit}},
			insert: func(events *jobs.Events, ctx context.Context, tx pgx.Tx) error {
				return events.DepositReported(ctx, tx, "DP1")
			},
			wantEvent: river.EventKindJobCancelled,
			wantLine:  `"level":"WARN","msg":"job finished","job.kind":"deposit.reported"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			db := testkit.Postgres(t).Connect(t)
			logs := &testkit.SyncBuffer{}
			client, err := jobs.NewClient(db.Pool(), slog.New(slog.NewJSONHandler(logs, nil)),
				jobs.Config{Concurrency: 1, SoftStopTimeout: time.Second}, tt.workers)
			require.NoError(t, err)
			events, cancel := client.Subscribe(tt.wantEvent)
			defer cancel()
			require.NoError(t, db.InTx(t.Context(), func(tx pgx.Tx) error { return tt.insert(jobs.NewEvents(client), t.Context(), tx) }))

			require.NoError(t, client.Start(t.Context()))
			t.Cleanup(func() { _ = client.Stop(context.WithoutCancel(t.Context())) })

			select {
			case <-events:
			case <-time.After(10 * time.Second):
				t.Fatal("the job was not worked")
			}
			require.Eventually(t, func() bool { return strings.Contains(logs.String(), tt.wantLine) }, 5*time.Second, 20*time.Millisecond, logs.String())
		})
	}
}
