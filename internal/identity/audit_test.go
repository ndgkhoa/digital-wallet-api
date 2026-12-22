package identity_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/audit"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
)

func TestService_AuditsWhatHappensToAnAccount(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	profile := f.register(t, "0912345678")
	session := f.login(t, "0912345678")
	_, refused := f.identity.Login(t.Context(), identity.LoginCommand{PhoneNumber: "0912345678", Password: "wrong password!"})
	actor, err := f.tokens.Verify(session.AccessToken.Value)
	require.NoError(t, err)
	require.NoError(t, f.identity.SetPIN(t.Context(), actor, identity.SetPINCommand{Password: password, PIN: "482917"}))
	for range 5 {
		_ = f.identity.VerifyPIN(t.Context(), actor.UserID, "000001")
	}
	require.NoError(t, f.identity.Logout(t.Context(), actor))

	records, err := f.audit.Of(t.Context(), profile.UserID)

	require.NoError(t, err)
	require.ErrorIs(t, refused, identity.ErrInvalidCredentials)
	actions := make([]audit.Action, len(records))
	for i, r := range records {
		actions[i] = r.Action
		require.Equal(t, profile.UserID, r.ActorID)
	}
	require.Equal(t, []audit.Action{"user.logged_in", "user.login_refused", "pin.set", "pin.locked", "user.logged_out"}, actions)
	require.Equal(t, actor.SessionID.String(), records[0].Details["session_id"])
	require.Equal(t, "2026-12-19T08:15:00Z", records[3].Details["locked_until"])
}

func TestClose_IsAudited(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	actor := f.actor(t, "0912345678")

	require.NoError(t, f.identity.Close(t.Context(), actor, identity.CloseCommand{Password: password}))

	records, err := f.audit.Of(t.Context(), actor.UserID)
	require.NoError(t, err)
	require.Equal(t, audit.Action("user.closed"), records[len(records)-1].Action)
}
