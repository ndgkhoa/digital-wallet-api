package identity

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/audit"
)

const (
	maxPINAttempts = 5
	pinLockout     = 15 * time.Minute
	// maxPINLockouts blocks the PIN after this many lockouts in a row, 15 wrong PINs, far below the 100
	// consecutive failures NIST SP 800-63B allows, so a million PINs cannot be walked through 5 every 15 minutes.
	maxPINLockouts = 3
)

var (
	ErrInvalidPIN        = errors.New("PIN must be 6 digits")
	ErrPINTooSimple      = errors.New("PIN must not repeat or count through digits")
	ErrPINTooCommon      = errors.New("PIN is one of the most commonly used")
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
	if commonPIN(c.PIN) {
		return ErrPINTooCommon
	}
	return nil
}

// SetPIN asks for the password, so a stolen access token cannot set a PIN.
func (s *Service) SetPIN(ctx context.Context, actor Actor, cmd SetPINCommand) error {
	if err := cmd.Validate(); err != nil {
		return err
	}
	hash, err := s.repo.passwordHash(ctx, actor.UserID)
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
		if err := s.repo.WithTx(tx).upsertPIN(ctx, actor.UserID, pinHash); err != nil {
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
		state, err := repo.lockPIN(ctx, userID)
		if err != nil {
			return err
		}
		now := s.deps.Clock.Now()
		switch {
		case state.attempts.lockouts >= maxPINLockouts:
			outcome = ErrPINBlocked
			return nil
		case state.attempts.lockedUntil.After(now):
			outcome = &PINLockedError{Until: state.attempts.lockedUntil, RetryAfter: state.attempts.lockedUntil.Sub(now)}
			return nil
		}
		ok, err := s.deps.PINHasher.Verify(ctx, userID, pin, state.hash)
		if err != nil {
			return err
		}
		if ok {
			if state.attempts == (pinAttempts{}) {
				return nil
			}
			return repo.savePINAttempts(ctx, userID, pinAttempts{})
		}
		outcome, err = s.wrongPIN(ctx, tx, userID, state.attempts, now)
		return err
	})
	if err != nil {
		return fmt.Errorf("verify PIN: %w", err)
	}
	return outcome
}

// wrongPIN counts a wrong PIN: the fifth in a row locks the PIN for a while, the third such lock blocks it.
func (s *Service) wrongPIN(ctx context.Context, tx pgx.Tx, userID uuid.UUID, a pinAttempts, now time.Time) (error, error) {
	repo := s.repo.WithTx(tx)
	if a.failedAttempts+1 < maxPINAttempts {
		a.failedAttempts++
		return &PINIncorrectError{AttemptsLeft: maxPINAttempts - a.failedAttempts}, repo.savePINAttempts(ctx, userID, a)
	}
	a.failedAttempts, a.lockouts = 0, a.lockouts+1
	if a.lockouts >= maxPINLockouts {
		a.lockedUntil = time.Time{}
		if err := repo.savePINAttempts(ctx, userID, a); err != nil {
			return nil, err
		}
		return ErrPINBlocked, s.deps.Audit.Write(ctx, tx, audit.Record{ActorID: userID, Action: "pin.blocked", SubjectID: userID})
	}
	a.lockedUntil = now.Add(pinLockout)
	if err := repo.savePINAttempts(ctx, userID, a); err != nil {
		return nil, err
	}
	locked := &PINLockedError{Until: a.lockedUntil, RetryAfter: pinLockout}
	return locked, s.deps.Audit.Write(ctx, tx, audit.Record{
		ActorID: userID, Action: "pin.locked", SubjectID: userID,
		Details: map[string]string{"locked_until": a.lockedUntil.UTC().Format(time.RFC3339)},
	})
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
