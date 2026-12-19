package identity_test

import (
	"bytes"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
)

func TestParsePhoneNumber(t *testing.T) {
	t.Parallel()
	for input, want := range map[string]identity.PhoneNumber{
		"0912345678":   "+84912345678",
		"+84387654321": "+84387654321",
	} {
		got, err := identity.ParsePhoneNumber(input)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	for _, tt := range []string{"", "912345678", "0212345678", "+8491234567", "+849123456789", "0912 345 678"} {
		_, err := identity.ParsePhoneNumber(tt)
		require.ErrorIs(t, err, identity.ErrInvalidPhoneNumber, tt)
	}
}

const phoneKey = "phone"

func TestPhoneNumber_IsMaskedInLogs(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).InfoContext(t.Context(), "user", slog.Any(phoneKey, identity.PhoneNumber("+84912345678")))

	require.Contains(t, buf.String(), `"phone":"+8491*****678"`)
	require.NotContains(t, buf.String(), "912345678")
	require.Equal(t, "***", identity.PhoneNumber("+84").Masked())
}

func TestActorTravelsInTheContext(t *testing.T) {
	t.Parallel()
	_, ok := identity.ActorFrom(t.Context())
	require.False(t, ok)

	actor := identity.Actor{Role: identity.RoleOperator}
	got, ok := identity.ActorFrom(identity.WithActor(t.Context(), actor))
	require.True(t, ok)
	require.Equal(t, actor, got)
}

func TestPINErrors_SayWhatToDo(t *testing.T) {
	t.Parallel()
	require.Equal(t, "PIN is incorrect; 2 attempts left", (&identity.PINIncorrectError{AttemptsLeft: 2}).Error())
	require.Equal(t, "PIN is locked until 2026-12-19T08:15:00Z", (&identity.PINLockedError{Until: tokenStart.Add(15 * 60e9)}).Error())
}
