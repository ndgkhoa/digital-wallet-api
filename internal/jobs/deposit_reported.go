package jobs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/ndgkhoa/digital-wallet-api/internal/funding"
)

// depositAttempts with River's backoff keeps asking for about three weeks.
const depositAttempts = 25

type DepositReportedArgs struct {
	BankTransactionID string `json:"bank_transaction_id"`
}

// DepositConfirmer confirms a reported deposit with the bank and credits it.
type DepositConfirmer interface {
	Confirm(ctx context.Context, bankTransactionID string) (funding.Deposit, error)
}

type DepositReportedWorker struct {
	river.WorkerDefaults[DepositReportedArgs]
	deposits DepositConfirmer
}

func (DepositReportedArgs) Kind() string { return "deposit.reported" }

func (DepositReportedArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: depositAttempts, UniqueOpts: river.UniqueOpts{ByArgs: true}}
}

// Timeout leaves room for one bank attempt and the posting.
func (w *DepositReportedWorker) Timeout(*river.Job[DepositReportedArgs]) time.Duration {
	return 30 * time.Second
}

// Work cancels on a definite no from the bank; anything else is retried.
func (w *DepositReportedWorker) Work(ctx context.Context, job *river.Job[DepositReportedArgs]) error {
	_, err := w.deposits.Confirm(ctx, job.Args.BankTransactionID)
	if errors.Is(err, funding.ErrNotADeposit) {
		return river.JobCancel(err)
	}
	return err
}

func (e *Events) DepositReported(ctx context.Context, tx pgx.Tx, bankTransactionID string) error {
	if _, err := e.client.InsertTx(ctx, tx, DepositReportedArgs{BankTransactionID: bankTransactionID}, nil); err != nil {
		return fmt.Errorf("insert deposit.reported: %w", err)
	}
	return nil
}
