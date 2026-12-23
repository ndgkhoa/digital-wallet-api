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

	tests := []struct {
		name string
		sql  string
	}{
		{name: "role", sql: "UPDATE users SET role = 'admin' WHERE id = $1"},
		{name: "consent", sql: "UPDATE users SET privacy_policy_version = 'x', consented_at = now() WHERE id = $1"},
		{name: "session expiry", sql: "UPDATE sessions SET expires_at = now() + interval '1 year' WHERE user_id = $1"},
		{name: "refresh token hash", sql: "UPDATE refresh_tokens SET token_hash = token_hash WHERE session_id IN (SELECT id FROM sessions WHERE user_id = $1)"},
		{name: "wallet account", sql: "UPDATE wallets SET account_id = account_id WHERE user_id = $1"},
		{name: "delete user", sql: "DELETE FROM users WHERE id = $1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := f.db.Pool().Exec(t.Context(), tt.sql, profile.UserID)

			var pgErr *pgconn.PgError
			require.ErrorAs(t, err, &pgErr)
			require.Equal(t, insufficientPrivilege, pgErr.Code)
		})
	}
}
