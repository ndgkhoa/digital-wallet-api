package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/cenkalti/backoff/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	maxTxAttempts      = 3
	minRetryBackoff    = 10 * time.Millisecond
	maxRetryBackoff    = 100 * time.Millisecond
	serializationError = "40001"
	deadlockDetected   = "40P01"
)

// InTx retries serialization failures and deadlocks, so fn must have no side effects.
func (db *DB) InTx(ctx context.Context, fn func(pgx.Tx) error) error {
	retry := backoff.NewExponentialBackOff()
	retry.InitialInterval, retry.MaxInterval = minRetryBackoff, maxRetryBackoff
	_, err := backoff.Retry(ctx, func() (struct{}, error) {
		err := pgx.BeginFunc(ctx, db.pool, fn)
		if err != nil && !retryable(err) {
			return struct{}{}, backoff.Permanent(err)
		}
		return struct{}{}, err
	}, backoff.WithBackOff(retry), backoff.WithMaxTries(maxTxAttempts), backoff.WithMaxElapsedTime(0))
	return err
}

// InTxValue is InTx for a function that returns a value; it returns what the last attempt returned.
func InTxValue[T any](ctx context.Context, db *DB, fn func(pgx.Tx) (T, error)) (T, error) {
	var out T
	err := db.InTx(ctx, func(tx pgx.Tx) error {
		var err error
		out, err = fn(tx)
		return err
	})
	return out, err
}

// InSnapshot runs fn in a read-only, consistent snapshot.
func (db *DB) InSnapshot(ctx context.Context, fn func(pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, db.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, fn)
}

func retryable(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}
	return pgErr.Code == serializationError || pgErr.Code == deadlockDetected
}
