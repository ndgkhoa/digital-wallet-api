package identity_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
)

func TestMerchant_IsFoundByItsCertificateWhileActive(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	cmd := identity.RegisterCommand{PhoneNumber: "0902000001", FullName: "Cửa hàng", Password: password, PrivacyPolicyVersion: policyVersion}
	profile, err := f.identity.RegisterMerchant(t.Context(), cmd, "spiffe://wallet/merchant/shop")
	require.NoError(t, err)
	wallets, err := identity.NewWallets(f.db)
	require.NoError(t, err)

	found, err := wallets.Merchant(t.Context(), "spiffe://wallet/merchant/shop")
	require.NoError(t, err)
	_, unknown := wallets.Merchant(t.Context(), "spiffe://wallet/merchant/other")
	require.NoError(t, f.identity.BindMerchant(t.Context(), profile.UserID, "spiffe://wallet/merchant/shop"), "binding again changes nothing")
	_, noIdentity := f.identity.RegisterMerchant(t.Context(), cmd, "")
	actor := identity.Actor{UserID: profile.UserID, SessionID: ids.New(), Role: identity.RoleMerchant}
	require.NoError(t, f.identity.Close(t.Context(), actor, identity.CloseCommand{Password: password}))
	_, closed := wallets.Merchant(t.Context(), "spiffe://wallet/merchant/shop")

	require.Equal(t, profile.UserID, found.UserID)
	require.ErrorIs(t, unknown, identity.ErrMerchantNotFound)
	require.ErrorIs(t, noIdentity, identity.ErrInvalidRegistration)
	require.ErrorIs(t, closed, identity.ErrMerchantNotFound)
}
