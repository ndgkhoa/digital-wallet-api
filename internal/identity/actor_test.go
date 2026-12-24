package identity_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
)

func TestActiveRole_IsAnActiveUsersRoleAndNoOneElses(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	operator := f.staff(t, "0912345678", identity.RoleOperator)
	staff, err := identity.NewStaff(f.db)
	require.NoError(t, err)

	got, err := staff.ActiveRole(t.Context(), operator.UserID)
	require.NoError(t, err)
	_, unknown := staff.ActiveRole(t.Context(), ids.New())

	require.Equal(t, identity.RoleOperator, got)
	require.ErrorIs(t, unknown, identity.ErrUserNotFound)
}

func TestNewStaff_NeedsADatabase(t *testing.T) {
	t.Parallel()

	_, err := identity.NewStaff(nil)

	require.ErrorContains(t, err, "staff needs a database")
}
