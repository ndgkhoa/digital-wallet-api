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
	tests := []struct {
		name    string
		input   string
		want    identity.PhoneNumber
		wantErr error
	}{
		{name: "local form", input: "0912345678", want: "+84912345678"},
		{name: "international form", input: "+84387654321", want: "+84387654321"},
		{name: "empty", input: "", wantErr: identity.ErrInvalidPhoneNumber},
		{name: "missing leading zero", input: "912345678", wantErr: identity.ErrInvalidPhoneNumber},
		{name: "landline prefix", input: "0212345678", wantErr: identity.ErrInvalidPhoneNumber},
		{name: "too short", input: "+8491234567", wantErr: identity.ErrInvalidPhoneNumber},
		{name: "too long", input: "+849123456789", wantErr: identity.ErrInvalidPhoneNumber},
		{name: "spaces", input: "0912 345 678", wantErr: identity.ErrInvalidPhoneNumber},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := identity.ParsePhoneNumber(tt.input)

			require.ErrorIs(t, err, tt.wantErr)
			require.Equal(t, tt.want, got)
		})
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
