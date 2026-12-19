package identity

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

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

func (e *PINIncorrectError) Error() string {
	return fmt.Sprintf("PIN is incorrect; %d attempts left", e.AttemptsLeft)
}

type PINLockedError struct {
	Until time.Time
}

func (e *PINLockedError) Error() string {
	return "PIN is locked until " + e.Until.Format(time.RFC3339)
}

type SetPINCommand struct {
	Password string
	PIN      string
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

// SetPIN asks for the password again, so a stolen access token cannot set a PIN and move money.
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
	pinHash, err := s.deps.Hasher.Hash(ctx, cmd.PIN)
	if err != nil {
		return err
	}
	return s.repo.UpsertPIN(ctx, actor.UserID, pinHash)
}

// VerifyPIN counts the attempt before checking it, so parallel guesses cannot exceed the limit.
func (s *Service) VerifyPIN(ctx context.Context, userID uuid.UUID, pin string) error {
	var (
		state    pinState
		attempts int
	)
	err := s.deps.DB.InTx(ctx, func(tx pgx.Tx) error {
		repo := s.repo.WithTx(tx)
		var err error
		if state, err = repo.LockPIN(ctx, userID); err != nil {
			return err
		}
		now := s.deps.Clock.Now()
		if state.lockedUntil.After(now) {
			return &PINLockedError{Until: state.lockedUntil}
		}
		if state.failedAttempts >= maxPINAttempts {
			return &PINLockedError{Until: now.Add(pinLockout)}
		}
		attempts = state.failedAttempts + 1
		return repo.SavePINAttempts(ctx, userID, attempts, time.Time{})
	})
	if err != nil {
		return fmt.Errorf("verify PIN: %w", err)
	}
	ok, err := s.deps.Hasher.Verify(ctx, pin, state.hash)
	switch {
	case err != nil:
		return err
	case ok:
		return s.repo.SavePINAttempts(ctx, userID, 0, time.Time{})
	case attempts < maxPINAttempts:
		return &PINIncorrectError{AttemptsLeft: maxPINAttempts - attempts}
	}
	until := s.deps.Clock.Now().Add(pinLockout)
	if err := s.repo.SavePINAttempts(ctx, userID, 0, until); err != nil {
		return err
	}
	return &PINLockedError{Until: until}
}
