package idempotency

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency/store"
)

type repository struct {
	q *store.Queries
}

type storedKey struct {
	operation   string
	fingerprint [sha256.Size]byte
	lockedUntil *time.Time
	outcome     Outcome
}

func (r *repository) WithTx(tx pgx.Tx) *repository {
	return &repository{q: r.q.WithTx(tx)}
}

func newRepository(db store.DBTX) *repository {
	return &repository{q: store.New(db)}
}

func (r *repository) claim(ctx context.Context, req Request, now, leaseUntil time.Time) (time.Time, bool, error) {
	until, err := r.q.ClaimKey(ctx, store.ClaimKeyParams{
		UserID: req.UserID, Key: req.Key, Operation: req.Operation, RequestHash: req.Fingerprint[:],
		LeaseUntil: leaseUntil, Now: now,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, fmt.Errorf("claim idempotency key: %w", err)
	}
	return until.UTC(), true, nil
}

func (r *repository) get(ctx context.Context, userID uuid.UUID, key string) (storedKey, error) {
	row, err := r.q.GetKey(ctx, userID, key)
	if err != nil {
		return storedKey{}, fmt.Errorf("get idempotency key: %w", err)
	}
	stored := storedKey{operation: row.Operation, lockedUntil: row.LockedUntil}
	copy(stored.fingerprint[:], row.RequestHash)
	if row.ResultID != nil {
		stored.outcome.ResultID = *row.ResultID
	}
	if row.ErrorCode != nil {
		stored.outcome.ErrorCode = *row.ErrorCode
	}
	return stored, nil
}

func (r *repository) finish(ctx context.Context, lease Lease, outcome Outcome, now time.Time) (bool, error) {
	params := store.FinishKeyParams{UserID: lease.userID, Key: lease.key, LeaseUntil: lease.until, Now: now}
	if outcome.ResultID != uuid.Nil {
		params.ResultID = &outcome.ResultID
	}
	if outcome.ErrorCode != "" {
		params.ErrorCode = &outcome.ErrorCode
	}
	rows, err := r.q.FinishKey(ctx, params)
	if err != nil {
		return false, fmt.Errorf("finish idempotency key: %w", err)
	}
	return rows == 1, nil
}

func (r *repository) release(ctx context.Context, lease Lease, now time.Time) error {
	return r.q.ReleaseKey(ctx, store.ReleaseKeyParams{Now: now, UserID: lease.userID, Key: lease.key, LeaseUntil: lease.until})
}
