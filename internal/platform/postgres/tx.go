package postgres

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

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

// InTx reruns fn on serialization failures and deadlocks, so fn must have no outside effects.
func (db *DB) InTx(ctx context.Context, fn func(pgx.Tx) error) error {
	var err error
	for attempt := 1; attempt <= maxTxAttempts; attempt++ {
		err = db.runTx(ctx, fn)
		if err == nil || !retryable(err) || attempt == maxTxAttempts {
			break
		}
		if waitErr := wait(ctx, backoff()); waitErr != nil {
			return errors.Join(err, waitErr)
		}
	}
	return err
}

func (db *DB) runTx(ctx context.Context, fn func(pgx.Tx) error) error {
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

func retryable(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}
	return pgErr.Code == serializationError || pgErr.Code == deadlockDetected
}

func backoff() time.Duration {
	return minRetryBackoff + rand.N(maxRetryBackoff-minRetryBackoff)
}

func wait(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// InSnapshot runs fn in a read-only transaction that sees one consistent state of the database.
func (db *DB) InSnapshot(ctx context.Context, fn func(pgx.Tx) error) error {
	tx, err := db.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return fmt.Errorf("begin snapshot: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	return fn(tx)
}
