package identity_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/audit"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/sample"
)

func TestFreeze_StopsClosureUntilLiftedAndAuditsBoth(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	profile := f.register(t, "0912345678")
	operator := f.staff(t, "0933000001", identity.RoleOperator)
	owner := identity.Actor{UserID: profile.UserID, SessionID: ids.New(), Role: identity.RoleCustomer}
	cmd := identity.FreezeCommand{WalletID: profile.WalletID, Reason: "  Customer reported a stolen phone  "}

	frozen, err := f.identity.Freeze(t.Context(), operator, cmd)
	require.NoError(t, err)
	_, again := f.identity.Freeze(t.Context(), operator, cmd)
	closeWhileFrozen := f.identity.Close(t.Context(), owner, identity.CloseCommand{Password: password})
	lifted, err := f.identity.Unfreeze(t.Context(), operator, identity.FreezeCommand{WalletID: profile.WalletID, Reason: "Phone recovered"})
	require.NoError(t, err)
	_, liftAgain := f.identity.Unfreeze(t.Context(), operator, cmd)

	require.Equal(t, identity.WalletFrozen, frozen.Status)
	require.Equal(t, profile.WalletID, frozen.WalletID)
	require.ErrorIs(t, again, identity.ErrWalletStatus)
	require.ErrorIs(t, closeWhileFrozen, identity.ErrWalletFrozen)
	require.Equal(t, identity.WalletActive, lifted.Status)
	require.ErrorIs(t, liftAgain, identity.ErrWalletStatus)
	records, err := f.audit.Of(t.Context(), profile.WalletID)
	require.NoError(t, err)
	require.Len(t, records, 2)
	require.Equal(t, audit.Action("wallet.frozen"), records[0].Action)
	require.Equal(t, operator.UserID, records[0].ActorID)
	require.Equal(t, "Customer reported a stolen phone", records[0].Details["reason"])
	require.Equal(t, audit.Action("wallet.unfrozen"), records[1].Action)
	require.NoError(t, f.identity.Close(t.Context(), owner, identity.CloseCommand{Password: password}), "closes once lifted")
}

func TestFreeze_Rejects(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	profile := f.register(t, "0912345678")
	operator := f.staff(t, "0933000001", identity.RoleOperator)

	_, unknown := f.identity.Freeze(t.Context(), operator, identity.FreezeCommand{WalletID: ids.New(), Reason: "fraud"})
	_, noReason := f.identity.Freeze(t.Context(), operator, identity.FreezeCommand{WalletID: profile.WalletID, Reason: "   "})
	_, tooLong := f.identity.Freeze(t.Context(), operator, identity.FreezeCommand{WalletID: profile.WalletID, Reason: strings.Repeat("x", 501)})
	owner := identity.Actor{UserID: profile.UserID, SessionID: ids.New(), Role: identity.RoleCustomer}
	require.NoError(t, f.identity.Close(t.Context(), owner, identity.CloseCommand{Password: password}))
	_, closed := f.identity.Freeze(t.Context(), operator, identity.FreezeCommand{WalletID: profile.WalletID, Reason: "fraud"})

	require.ErrorIs(t, unknown, identity.ErrWalletUnknown)
	require.ErrorIs(t, noReason, identity.ErrInvalidReason)
	require.ErrorIs(t, tooLong, identity.ErrInvalidReason)
	require.ErrorIs(t, closed, identity.ErrWalletStatus)
}

func (f fixture) staff(tb testing.TB, phone string, role identity.Role) identity.Actor {
	tb.Helper()
	profile, err := f.identity.CreateUser(tb.Context(), identity.RegisterCommand{
		PhoneNumber: phone, FullName: sample.Get().TestData.StaffName, Password: password, PrivacyPolicyVersion: policyVersion,
	}, role)
	require.NoError(tb, err)
	return identity.Actor{UserID: profile.UserID, SessionID: ids.New(), Role: role}
}

func TestFullName_IsTheRecipientsAndFailsForNoOne(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	profile := f.register(t, "0912345678")

	name, err := f.identity.FullName(t.Context(), profile.UserID)
	_, missing := f.identity.FullName(t.Context(), ids.New())

	require.NoError(t, err)
	require.Equal(t, sample.Get().TestData.CustomerName, name)
	require.ErrorIs(t, missing, identity.ErrUserNotFound)
}
