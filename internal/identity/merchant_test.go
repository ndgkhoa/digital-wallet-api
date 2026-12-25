package identity_test

import (
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/sample"
)

func TestMerchant_IsFoundByItsCertificateWhileActive(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	cmd := identity.RegisterCommand{PhoneNumber: "0902000001", FullName: sample.Get().TestData.MerchantName, Password: password, PrivacyPolicyVersion: policyVersion}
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

func TestRegisterMerchant_OpensAReceiptAccountPerShard(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	cmd := identity.RegisterCommand{PhoneNumber: "0902000002", FullName: sample.Get().TestData.MerchantName, Password: password, PrivacyPolicyVersion: policyVersion}
	merchant, err := f.identity.RegisterMerchant(t.Context(), cmd, "spiffe://wallet/merchant/receipts")
	require.NoError(t, err)
	customer := f.register(t, "0902000003")
	merchantWallet, err := f.identity.WalletOf(t.Context(), merchant.UserID)
	require.NoError(t, err)
	customerWallet, err := f.identity.WalletOf(t.Context(), customer.UserID)
	require.NoError(t, err)

	receipts, err := f.identity.ReceiptAccounts(t.Context(), merchantWallet.AccountID)
	require.NoError(t, err)
	none, err := f.identity.ReceiptAccounts(t.Context(), customerWallet.AccountID)
	require.NoError(t, err)

	require.Len(t, receipts, ledger.Shards)
	require.Len(t, slices.Compact(slices.SortedFunc(slices.Values(receipts), compareIDs)), ledger.Shards)
	require.NotContains(t, receipts, merchantWallet.AccountID)
	require.Empty(t, none)
	key := ids.New()
	require.Equal(t, receipts[ledger.ShardOf(key)], receipts.For(merchantWallet.AccountID, key))
	require.Equal(t, customerWallet.AccountID, none.For(customerWallet.AccountID, key))
}

func TestClose_RefusesAMerchantWithMoneyInAReceiptAccount(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	cmd := identity.RegisterCommand{PhoneNumber: "0902000004", FullName: sample.Get().TestData.MerchantName, Password: password, PrivacyPolicyVersion: policyVersion}
	merchant, err := f.identity.RegisterMerchant(t.Context(), cmd, "spiffe://wallet/merchant/paid")
	require.NoError(t, err)
	wallet, err := f.identity.WalletOf(t.Context(), merchant.UserID)
	require.NoError(t, err)
	receipts, err := f.identity.ReceiptAccounts(t.Context(), wallet.AccountID)
	require.NoError(t, err)
	f.credit(t, receipts[ledger.Shards-1], 10_000)
	actor := identity.Actor{UserID: merchant.UserID, SessionID: ids.New(), Role: identity.RoleMerchant}

	err = f.identity.Close(t.Context(), actor, identity.CloseCommand{Password: password})

	require.ErrorIs(t, err, identity.ErrBalanceNotZero)
}

func compareIDs(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) }
