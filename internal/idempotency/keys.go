// Package idempotency replays the first result when a request is retried with its key.
package idempotency

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
)

var (
	ErrInProgress = errors.New("a request with this idempotency key has not finished")
	ErrReused     = errors.New("idempotency key was used for a different request")
	ErrLeaseLost  = errors.New("idempotency key was taken over after its lease ran out")
	ErrInvalidKey = errors.New("idempotency key must be 16 to 64 letters, digits, - or _")
)

// Request names one attempt: the same user, key and fingerprint mean the same request.
type Request struct {
	UserID      uuid.UUID
	Key         string
	Operation   string
	Fingerprint [sha256.Size]byte
}

// Outcome is the first attempt's result ID or error code.
type Outcome struct {
	ResultID  uuid.UUID
	ErrorCode string
}

// Mismatches are finished keys whose result row is missing, and result rows that no key names;
// both are zero when every acknowledged request exists exactly once.
type Mismatches struct {
	KeysWithoutResult int64
	ResultsWithoutKey int64
}

// Lease must be presented to Finish, so a request that outlived it cannot commit.
type Lease struct {
	userID uuid.UUID
	key    string
	until  time.Time
}

// Claim holds a Lease for a new attempt, or the stored Outcome to replay.
type Claim struct {
	Lease  *Lease
	Replay *Outcome
}

type Keys struct {
	db       *postgres.DB
	repo     *repository
	clock    clock.Clock
	leaseTTL time.Duration
}

// NewKeys needs a lease longer than any request, or a takeover could double-commit.
func NewKeys(db *postgres.DB, clk clock.Clock, leaseTTL time.Duration) (*Keys, error) {
	if db == nil || clk == nil || leaseTTL <= 0 {
		return nil, errors.New("idempotency keys need a database, a clock and a positive lease")
	}
	return &Keys{db: db, repo: newRepository(db.Pool()), clock: clk, leaseTTL: leaseTTL}, nil
}

// Claim runs outside the caller's transaction, so parallel retries see it at once.
func (k *Keys) Claim(ctx context.Context, req Request) (Claim, error) {
	now := k.clock.Now()
	until, claimed, err := k.repo.claim(ctx, req, now, now.Add(k.leaseTTL))
	if err != nil {
		return Claim{}, err
	}
	if claimed {
		return Claim{Lease: &Lease{userID: req.UserID, key: req.Key, until: until}}, nil
	}
	stored, err := k.repo.get(ctx, req.UserID, req.Key)
	if err != nil {
		return Claim{}, err
	}
	switch {
	case stored.operation != req.Operation || stored.fingerprint != req.Fingerprint:
		return Claim{}, ErrReused
	case stored.lockedUntil != nil:
		return Claim{}, ErrInProgress
	}
	return Claim{Replay: &stored.outcome}, nil
}

// Finish stores the outcome in the caller's transaction, committing with the result.
func (k *Keys) Finish(ctx context.Context, tx pgx.Tx, lease Lease, outcome Outcome) error {
	if (outcome.ResultID == uuid.Nil) == (outcome.ErrorCode == "") {
		return errors.New("an outcome has either a result ID or an error code")
	}
	finished, err := k.repo.WithTx(tx).finish(ctx, lease, outcome, k.clock.Now())
	if err != nil {
		return err
	}
	if !finished {
		return ErrLeaseLost
	}
	return nil
}

// Release frees the key after a failure that changed nothing.
func (k *Keys) Release(ctx context.Context, lease Lease) error {
	if err := k.repo.release(ctx, lease, k.clock.Now()); err != nil {
		return fmt.Errorf("release idempotency key: %w", err)
	}
	return nil
}

var keyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)

// ValidKey checks a client's key before any claim, the same rule for every operation.
func ValidKey(key string) error {
	if !keyPattern.MatchString(key) {
		return ErrInvalidKey
	}
	return nil
}
