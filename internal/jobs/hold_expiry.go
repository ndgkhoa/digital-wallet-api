package jobs

import (
	"context"
	"time"

	"github.com/riverqueue/river"
)

const (
	// expiryEvery is how late an expired hold may be released at most, plus one batch.
	expiryEvery = time.Minute
	// expiryBatch bounds one run, so one slow run does not hold its job past the timeout.
	expiryBatch = 100
)

// HoldsExpiredArgs is inserted by River's periodic scheduler; it has no arguments.
type HoldsExpiredArgs struct{}

// HoldExpirer ends payments past their deadline, unapproved or held, and says how many it ended.
type HoldExpirer interface {
	ReleaseExpired(ctx context.Context, limit int) (int, error)
}

type HoldsExpiredWorker struct {
	river.WorkerDefaults[HoldsExpiredArgs]
	holds HoldExpirer
}

func (HoldsExpiredArgs) Kind() string { return "hold.expired" }

// Work runs again at once while a full batch comes back, so a backlog drains without waiting a minute.
func (w *HoldsExpiredWorker) Work(ctx context.Context, _ *river.Job[HoldsExpiredArgs]) error {
	released, err := w.holds.ReleaseExpired(ctx, expiryBatch)
	if err != nil {
		return err
	}
	if released == expiryBatch {
		return river.JobSnooze(time.Second)
	}
	return nil
}

func holdExpiryJob() *river.PeriodicJob {
	return river.NewPeriodicJob(river.PeriodicInterval(expiryEvery),
		func() (river.JobArgs, *river.InsertOpts) { return HoldsExpiredArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}
