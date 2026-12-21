package identity_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
)

func TestSetPINCommand_Validate(t *testing.T) {
	t.Parallel()
	for pin, want := range map[string]error{
		"482917": nil,
		"112358": nil,
		"12345":  identity.ErrInvalidPIN,
		"12345a": identity.ErrInvalidPIN,
		"１２３４５６": identity.ErrInvalidPIN,
		"000000": identity.ErrPINTooSimple,
		"123456": identity.ErrPINTooSimple,
		"987654": identity.ErrPINTooSimple,
	} {
		require.ErrorIs(t, identity.SetPINCommand{PIN: pin}.Validate(), want, pin)
	}
}

func (f fixture) actor(t *testing.T, phone string) identity.Actor {
	t.Helper()
	f.register(t, phone)
	actor, err := f.tokens.Verify(f.login(t, phone).AccessToken.Value)
	require.NoError(t, err)
	return actor
}

func TestSetPIN_NeedsThePassword(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	actor := f.actor(t, "0912345678")

	err := f.identity.SetPIN(t.Context(), actor, identity.SetPINCommand{Password: "wrong password", PIN: "482917"})
	require.ErrorIs(t, err, identity.ErrPasswordIncorrect)
	require.ErrorIs(t, f.identity.VerifyPIN(t.Context(), actor.UserID, "482917"), identity.ErrPINNotSet)

	require.NoError(t, f.identity.SetPIN(t.Context(), actor, identity.SetPINCommand{Password: password, PIN: "482917"}))
	require.NoError(t, f.identity.VerifyPIN(t.Context(), actor.UserID, "482917"))
}

func TestVerifyPIN_LocksAfterFiveWrongAttempts(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	actor := f.actor(t, "0912345678")
	require.NoError(t, f.identity.SetPIN(t.Context(), actor, identity.SetPINCommand{Password: password, PIN: "482917"}))

	require.ErrorAs(t, f.identity.VerifyPIN(t.Context(), actor.UserID, "000001"), new(*identity.PINIncorrectError))
	require.NoError(t, f.identity.VerifyPIN(t.Context(), actor.UserID, "482917"), "a right PIN resets the count")
	for left := 4; left >= 1; left-- {
		var incorrect *identity.PINIncorrectError
		require.ErrorAs(t, f.identity.VerifyPIN(t.Context(), actor.UserID, "000001"), &incorrect)
		require.Equal(t, left, incorrect.AttemptsLeft)
	}
	var locked *identity.PINLockedError
	require.ErrorAs(t, f.identity.VerifyPIN(t.Context(), actor.UserID, "000001"), &locked)
	require.Equal(t, tokenStart.Add(15*time.Minute), locked.Until)

	require.ErrorAs(t, f.identity.VerifyPIN(t.Context(), actor.UserID, "482917"), &locked, "even the right PIN waits")
	f.clock.Advance(15 * time.Minute)
	require.NoError(t, f.identity.VerifyPIN(t.Context(), actor.UserID, "482917"))
}

func TestVerifyPIN_ParallelGuessesStopAtTheLimit(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	actor := f.actor(t, "0912345678")
	require.NoError(t, f.identity.SetPIN(t.Context(), actor, identity.SetPINCommand{Password: password, PIN: "482917"}))

	const guesses = 12
	errs := make([]error, guesses)
	var wg sync.WaitGroup
	for i := range guesses {
		wg.Go(func() { errs[i] = f.identity.VerifyPIN(t.Context(), actor.UserID, "000001") })
	}
	wg.Wait()

	checked := 0
	for _, err := range errs {
		var incorrect *identity.PINIncorrectError
		var locked *identity.PINLockedError
		switch {
		case errors.As(err, &incorrect):
			checked++
		case errors.As(err, &locked):
		default:
			t.Fatalf("unexpected error %v", err)
		}
	}
	require.Equal(t, 4, checked, "four guesses are told they are wrong; the fifth locks")
}

func TestVerifyPIN_ParallelRightPINsNeverLock(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	actor := f.actor(t, "0912345678")
	require.NoError(t, f.identity.SetPIN(t.Context(), actor, identity.SetPINCommand{Password: password, PIN: "482917"}))
	require.Error(t, f.identity.VerifyPIN(t.Context(), actor.UserID, "000001"))

	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if err := f.identity.VerifyPIN(t.Context(), actor.UserID, "482917"); err != nil {
				t.Errorf("right PIN refused: %v", err)
			}
		})
	}
	wg.Wait()
}
