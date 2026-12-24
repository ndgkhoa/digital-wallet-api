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
	tests := []struct {
		name    string
		pin     string
		wantErr error
	}{
		{name: "random digits", pin: "482917"},
		{name: "repeats a digit but no pattern", pin: "112358"},
		{name: "five digits", pin: "12345", wantErr: identity.ErrInvalidPIN},
		{name: "a letter", pin: "12345a", wantErr: identity.ErrInvalidPIN},
		{name: "full-width digits", pin: "１２３４５６", wantErr: identity.ErrInvalidPIN},
		{name: "one repeated digit", pin: "000000", wantErr: identity.ErrPINTooSimple},
		{name: "counting up", pin: "123456", wantErr: identity.ErrPINTooSimple},
		{name: "counting down", pin: "987654", wantErr: identity.ErrPINTooSimple},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := identity.SetPINCommand{PIN: tt.pin}.Validate()

			require.ErrorIs(t, err, tt.wantErr)
		})
	}
}

func (f fixture) actor(tb testing.TB, phone string) identity.Actor {
	tb.Helper()
	f.register(tb, phone)
	actor, err := f.tokens.Verify(f.login(tb, phone).AccessToken.Value)
	require.NoError(tb, err)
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
	var incorrect *identity.PINIncorrectError
	require.ErrorAs(t, f.identity.VerifyPIN(t.Context(), actor.UserID, "000001"), &incorrect)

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

// lockOnce enters five wrong PINs, then waits the lock out.
func (f fixture) lockOnce(tb testing.TB, actor identity.Actor) error {
	tb.Helper()
	var err error
	for range 5 {
		err = f.identity.VerifyPIN(tb.Context(), actor.UserID, "000001")
	}
	f.clock.Advance(15*time.Minute + time.Second)
	return err
}

func TestVerifyPIN_BlocksAfterThreeLockoutsInARowUntilSetAgain(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	actor := f.actor(t, "0912345678")
	require.NoError(t, f.identity.SetPIN(t.Context(), actor, identity.SetPINCommand{Password: password, PIN: "482917"}))

	first, second, third := f.lockOnce(t, actor), f.lockOnce(t, actor), f.lockOnce(t, actor)
	f.clock.Advance(24 * time.Hour)
	rightPIN := f.identity.VerifyPIN(t.Context(), actor.UserID, "482917")
	require.NoError(t, f.identity.SetPIN(t.Context(), actor, identity.SetPINCommand{Password: password, PIN: "482917"}))
	afterReset := f.identity.VerifyPIN(t.Context(), actor.UserID, "482917")

	require.ErrorAs(t, first, new(*identity.PINLockedError))
	require.ErrorAs(t, second, new(*identity.PINLockedError))
	require.ErrorIs(t, third, identity.ErrPINBlocked)
	require.ErrorIs(t, rightPIN, identity.ErrPINBlocked, "time does not lift a block")
	require.NoError(t, afterReset, "setting the PIN again with the password lifts it")
	records, err := f.audit.Of(t.Context(), actor.UserID)
	require.NoError(t, err)
	actions := make([]string, 0, len(records))
	for _, r := range records {
		actions = append(actions, string(r.Action))
	}
	require.Contains(t, actions, "pin.blocked")
}

func TestVerifyPIN_ARightPINStartsTheLockoutsAgain(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	actor := f.actor(t, "0912345678")
	require.NoError(t, f.identity.SetPIN(t.Context(), actor, identity.SetPINCommand{Password: password, PIN: "482917"}))

	_, _ = f.lockOnce(t, actor), f.lockOnce(t, actor)
	require.NoError(t, f.identity.VerifyPIN(t.Context(), actor.UserID, "482917"))
	third, fourth := f.lockOnce(t, actor), f.lockOnce(t, actor)

	require.ErrorAs(t, third, new(*identity.PINLockedError))
	require.ErrorAs(t, fourth, new(*identity.PINLockedError), "two locks after a right PIN are not three in a row")
}
