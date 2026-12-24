package testkit

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/sample"
)

// Customer is a registered customer who has set the sample PIN.
type Customer struct {
	ID     uuid.UUID
	Wallet identity.Wallet
}

// NewCustomer registers a customer with the sample password and sets the sample PIN.
func NewCustomer(tb testing.TB, service *identity.Service, phone string) Customer {
	tb.Helper()
	samples := sample.Get()
	profile, err := service.Register(tb.Context(), identity.RegisterCommand{
		PhoneNumber: phone, FullName: samples.TestData.CustomerName, Password: sample.Password(), PrivacyPolicyVersion: samples.PrivacyPolicyVersion,
	})
	require.NoError(tb, err)
	actor := identity.Actor{UserID: profile.UserID, SessionID: ids.New(), Role: identity.RoleCustomer}
	require.NoError(tb, service.SetPIN(tb.Context(), actor, identity.SetPINCommand{Password: sample.Password(), PIN: sample.PIN()}))
	wallet, err := service.WalletOf(tb.Context(), profile.UserID)
	require.NoError(tb, err)
	return Customer{ID: profile.UserID, Wallet: wallet}
}
