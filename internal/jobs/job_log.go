package jobs

import (
	"context"
	"log/slog"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry/logkey"
)

// jobLog writes the one summary line each job ends with, as the logging conventions ask.
type jobLog struct {
	river.MiddlewareDefaults
	logger *slog.Logger
}

func (m *jobLog) Work(ctx context.Context, job *rivertype.JobRow, doInner func(context.Context) error) error {
	start := time.Now()
	err := doInner(ctx)
	attrs := []slog.Attr{
		slog.String(logkey.JobKind, job.Kind),
		slog.Int64(logkey.JobID, job.ID),
		slog.Int(logkey.JobAttempt, job.Attempt),
		slog.Int64(logkey.DurationMS, time.Since(start).Milliseconds()),
	}
	level := slog.LevelInfo
	if err != nil {
		level = slog.LevelError
		attrs = append(attrs, slog.String(logkey.Error, err.Error()))
	}
	m.logger.LogAttrs(ctx, level, "job finished", attrs...)
	return err
}
