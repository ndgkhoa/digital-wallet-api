package jobs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"

	"github.com/ndgkhoa/digital-wallet-api/internal/funding"
)

const (
	// payoutTimeout covers one status query and a payout with all its retries.
	payoutTimeout = time.Minute
	// payoutRecheck is how long to wait before asking a bank that is still processing.
	payoutRecheck = 30 * time.Second
)

type WithdrawalRequestedArgs struct {
	WithdrawalID uuid.UUID `json:"withdrawal_id"`
}

// WithdrawalReportedArgs follows a callback, apart so neither job waits.
type WithdrawalReportedArgs struct {
	WithdrawalID uuid.UUID `json:"withdrawal_id"`
}

// PayoutAdvancer pays a withdrawal out and settles it on a definite answer.
type PayoutAdvancer interface {
	Advance(ctx context.Context, id uuid.UUID) (funding.Withdrawal, error)
}

type WithdrawalRequestedWorker struct {
	river.WorkerDefaults[WithdrawalRequestedArgs]
	payouts PayoutAdvancer
}

type WithdrawalReportedWorker struct {
	river.WorkerDefaults[WithdrawalReportedArgs]
	payouts PayoutAdvancer
	delay   prometheus.Histogram
}

func (WithdrawalRequestedArgs) Kind() string { return "withdrawal.requested" }
func (WithdrawalReportedArgs) Kind() string  { return "withdrawal.reported" }

func (WithdrawalRequestedArgs) InsertOpts() river.InsertOpts { return bankJobOpts() }
func (WithdrawalReportedArgs) InsertOpts() river.InsertOpts  { return bankJobOpts() }

func (w *WithdrawalRequestedWorker) Timeout(*river.Job[WithdrawalRequestedArgs]) time.Duration {
	return payoutTimeout
}

func (w *WithdrawalReportedWorker) Timeout(*river.Job[WithdrawalReportedArgs]) time.Duration {
	return payoutTimeout
}

func (w *WithdrawalRequestedWorker) Work(ctx context.Context, job *river.Job[WithdrawalRequestedArgs]) error {
	return advance(ctx, w.payouts, job.Args.WithdrawalID)
}

// Work measures from the callback, which is when the bank answered.
func (w *WithdrawalReportedWorker) Work(ctx context.Context, job *river.Job[WithdrawalReportedArgs]) error {
	err := advance(ctx, w.payouts, job.Args.WithdrawalID)
	if err == nil {
		observeSince(w.delay, job.CreatedAt)
	}
	return err
}

func (e *Events) WithdrawalRequested(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	if _, err := e.client.InsertTx(ctx, tx, WithdrawalRequestedArgs{WithdrawalID: id}, nil); err != nil {
		return fmt.Errorf("insert withdrawal.requested: %w", err)
	}
	return nil
}

func (e *Events) WithdrawalReported(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	if _, err := e.client.InsertTx(ctx, tx, WithdrawalReportedArgs{WithdrawalID: id}, nil); err != nil {
		return fmt.Errorf("insert withdrawal.reported: %w", err)
	}
	return nil
}

// advance waits on a busy bank; no answer is retried with backoff.
func advance(ctx context.Context, payouts PayoutAdvancer, id uuid.UUID) error {
	_, err := payouts.Advance(ctx, id)
	if errors.Is(err, funding.ErrPayoutProcessing) {
		return river.JobSnooze(payoutRecheck)
	}
	return err
}

// bankJobOpts asks for about three weeks, one job per withdrawal or deposit.
func bankJobOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: bankAttempts, UniqueOpts: river.UniqueOpts{ByArgs: true}}
}
