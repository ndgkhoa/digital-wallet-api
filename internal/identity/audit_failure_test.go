package identity_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
)

// failAudit makes every audit insert fail, as a full disk would.
func (f fixture) failAudit(tb testing.TB) {
	tb.Helper()
	conn, err := pgx.Connect(tb.Context(), f.database.OwnerURL)
	require.NoError(tb, err)
	defer func() { _ = conn.Close(context.Background()) }()
	_, err = conn.Exec(tb.Context(), `CREATE OR REPLACE FUNCTION fail_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected failure'; END $$`)
	require.NoError(tb, err)
	_, err = conn.Exec(tb.Context(), "CREATE TRIGGER fail_audit BEFORE INSERT ON audit_records FOR EACH ROW EXECUTE FUNCTION fail_audit()")
	require.NoError(tb, err)
}

func TestService_FailsWhatItCannotAudit(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	actor := f.actor(t, "0912345678")
	refresh := f.login(t, "0912345678").RefreshToken
	_, err := f.identity.Refresh(t.Context(), refresh)
	require.NoError(t, err)
	require.NoError(t, f.identity.SetPIN(t.Context(), actor, identity.SetPINCommand{Password: password, PIN: "482917"}))
	for range 4 {
		_ = f.identity.VerifyPIN(t.Context(), actor.UserID, "000001")
	}
	f.failAudit(t)

	_, login := f.identity.Login(t.Context(), identity.LoginCommand{PhoneNumber: "0912345678", Password: password})
	_, refused := f.identity.Login(t.Context(), identity.LoginCommand{PhoneNumber: "0912345678", Password: "wrong password!"})
	pin := f.identity.SetPIN(t.Context(), actor, identity.SetPINCommand{Password: password, PIN: "582917"})
	lock := f.identity.VerifyPIN(t.Context(), actor.UserID, "000001")
	logout := f.identity.Logout(t.Context(), actor)
	closed := f.identity.Close(t.Context(), actor, identity.CloseCommand{Password: password})
	_, reused := f.identity.Refresh(t.Context(), refresh)

	require.ErrorContains(t, login, "injected failure")
	require.ErrorContains(t, pin, "injected failure")
	require.ErrorContains(t, lock, "injected failure")
	require.ErrorContains(t, logout, "injected failure")
	require.ErrorContains(t, closed, "injected failure")
	require.ErrorContains(t, reused, "injected failure", "a reused token that cannot be audited revokes nothing")
	require.ErrorIs(t, refused, identity.ErrInvalidCredentials, "a refused login stays refused")
	require.ErrorContains(t, refused, "injected failure")
	_, err = f.identity.Profile(t.Context(), actor)
	require.NoError(t, err, "the account is still open: closing rolled back")
	require.NoError(t, f.identity.VerifyPIN(t.Context(), actor.UserID, "482917"), "the old PIN still works and the lock rolled back")
}
