package identity_test

import (
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
)

const insufficientPrivilege = "42501"

func TestSchema_AppRoleCannotChangeRolesConsentOrTokens(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	profile := f.register(t, "0912345678")
	f.login(t, "0912345678")

	for _, tt := range []string{
		"UPDATE users SET role = 'admin' WHERE id = $1",
		"UPDATE users SET privacy_policy_version = 'x', consented_at = now() WHERE id = $1",
		"UPDATE sessions SET expires_at = now() + interval '1 year' WHERE user_id = $1",
		"UPDATE refresh_tokens SET token_hash = token_hash WHERE session_id IN (SELECT id FROM sessions WHERE user_id = $1)",
		"UPDATE wallets SET account_id = account_id WHERE user_id = $1",
		"DELETE FROM users WHERE id = $1",
	} {
		_, err := f.db.Pool().Exec(t.Context(), tt, profile.UserID)
		var pgErr *pgconn.PgError
		require.ErrorAs(t, err, &pgErr, tt)
		require.Equal(t, insufficientPrivilege, pgErr.Code, tt)
	}
}
