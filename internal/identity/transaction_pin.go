package identity

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/ndgkhoa/digital-wallet-api/internal/audit"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	maxPINAttempts = 5
	pinLockout     = 15 * time.Minute
)

var (
	ErrInvalidPIN        = errors.New("PIN must be 6 digits")
	ErrPINTooSimple      = errors.New("PIN must not repeat or count through digits")
	ErrPINNotSet         = errors.New("transaction PIN is not set")
	ErrPasswordIncorrect = errors.New("password is incorrect")

	sixDigits = regexp.MustCompile(`^[0-9]{6}$`)
)

type PINIncorrectError struct {
	AttemptsLeft int
}

type PINLockedError struct {
	Until time.Time
	// RetryAfter is measured on the service clock, so callers need no clock of their own.
	RetryAfter time.Duration
}

type SetPINCommand struct {
	Password string
	PIN      string
}

func (e *PINIncorrectError) Error() string {
	return fmt.Sprintf("PIN is incorrect; %d attempts left", e.AttemptsLeft)
}

func (e *PINLockedError) Error() string {
	return "PIN is locked until " + e.Until.Format(time.RFC3339)
}

func (c SetPINCommand) Validate() error {
	if !sixDigits.MatchString(c.PIN) {
		return ErrInvalidPIN
	}
	if simplePIN(c.PIN) {
		return ErrPINTooSimple
	}
	return nil
}

// SetPIN asks for the password, so a stolen access token cannot set a PIN.
func (s *Service) SetPIN(ctx context.Context, actor Actor, cmd SetPINCommand) error {
	if err := cmd.Validate(); err != nil {
		return err
	}
	hash, err := s.repo.PasswordHash(ctx, actor.UserID)
	if err != nil {
		return err
	}
	ok, err := s.deps.Hasher.Verify(ctx, cmd.Password, hash)
	if err != nil {
		return err
	}
	if !ok {
		return ErrPasswordIncorrect
	}
	pinHash, err := s.deps.PINHasher.Hash(ctx, actor.UserID, cmd.PIN)
	if err != nil {
		return err
	}
	return s.deps.DB.InTx(ctx, func(tx pgx.Tx) error {
		if err := s.repo.WithTx(tx).UpsertPIN(ctx, actor.UserID, pinHash); err != nil {
			return err
		}
		return s.deps.Audit.Write(ctx, tx, audit.Record{ActorID: actor.UserID, Action: "pin.set", SubjectID: actor.UserID})
	})
}

// VerifyPIN checks and counts under the row lock, so parallel guesses stay capped.
func (s *Service) VerifyPIN(ctx context.Context, userID uuid.UUID, pin string) error {
	var outcome error
	err := s.deps.DB.InTx(ctx, func(tx pgx.Tx) error {
		repo := s.repo.WithTx(tx)
		state, err := repo.LockPIN(ctx, userID)
		if err != nil {
			return err
		}
		now := s.deps.Clock.Now()
		if state.lockedUntil.After(now) {
			outcome = &PINLockedError{Until: state.lockedUntil, RetryAfter: state.lockedUntil.Sub(now)}
			return nil
		}
		ok, err := s.deps.PINHasher.Verify(ctx, userID, pin, state.hash)
		switch {
		case err != nil:
			return err
		case ok && state.failedAttempts == 0:
			outcome = nil
			return nil
		case ok:
			outcome = nil
			return repo.SavePINAttempts(ctx, userID, 0, time.Time{})
		case state.failedAttempts+1 < maxPINAttempts:
			outcome = &PINIncorrectError{AttemptsLeft: maxPINAttempts - state.failedAttempts - 1}
			return repo.SavePINAttempts(ctx, userID, state.failedAttempts+1, time.Time{})
		}
		until := now.Add(pinLockout)
		outcome = &PINLockedError{Until: until, RetryAfter: pinLockout}
		if err := repo.SavePINAttempts(ctx, userID, 0, until); err != nil {
			return err
		}
		return s.deps.Audit.Write(ctx, tx, audit.Record{
			ActorID: userID, Action: "pin.locked", SubjectID: userID,
			Details: map[string]string{"locked_until": until.UTC().Format(time.RFC3339)},
		})
	})
	if err != nil {
		return fmt.Errorf("verify PIN: %w", err)
	}
	return outcome
}

// simplePIN rejects one repeated digit and runs such as 123456 or 987654.
func simplePIN(pin string) bool {
	same, up, down := true, true, true
	for i := 1; i < len(pin); i++ {
		step := int(pin[i]) - int(pin[i-1])
		same = same && step == 0
		up = up && step == 1
		down = down && step == -1
	}
	return same || up || down
}
