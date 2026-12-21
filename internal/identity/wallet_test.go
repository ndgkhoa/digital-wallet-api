package identity_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
)

func TestFindWallet_ByPhoneOrID(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	profile := f.register(t, "0912345678")

	own, err := f.identity.WalletOf(t.Context(), profile.UserID)
	require.NoError(t, err)
	require.Equal(t, identity.Wallet{ID: profile.WalletID, UserID: profile.UserID, AccountID: own.AccountID, Currency: money.VND, Status: identity.WalletActive}, own)

	byPhone, err := f.identity.FindWallet(t.Context(), identity.WalletRef{PhoneNumber: "+84912345678"})
	require.NoError(t, err)
	require.Equal(t, own, byPhone)
	byID, err := f.identity.FindWallet(t.Context(), identity.WalletRef{ID: own.ID})
	require.NoError(t, err)
	require.Equal(t, own, byID)

	var statuses map[uuid.UUID]identity.WalletStatus
	require.NoError(t, f.db.InTx(t.Context(), func(tx pgx.Tx) error {
		statuses, err = f.identity.WalletStatuses(t.Context(), tx, own.ID, ids.New())
		return err
	}))
	require.Equal(t, map[uuid.UUID]identity.WalletStatus{own.ID: identity.WalletActive}, statuses)
}

func TestFindWallet_Rejects(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	actor := f.actor(t, "0912345678")
	for _, ref := range []identity.WalletRef{
		{PhoneNumber: "0987654321"},
		{ID: ids.New()},
	} {
		_, err := f.identity.FindWallet(t.Context(), ref)
		require.ErrorIs(t, err, identity.ErrWalletNotFound, "%+v", ref)
	}
	_, err := f.identity.FindWallet(t.Context(), identity.WalletRef{PhoneNumber: "12"})
	require.ErrorIs(t, err, identity.ErrInvalidPhoneNumber)
	_, err = f.identity.FindWallet(t.Context(), identity.WalletRef{})
	require.Error(t, err)

	profile, err := f.identity.Profile(t.Context(), actor)
	require.NoError(t, err)
	require.NoError(t, f.identity.Close(t.Context(), actor, identity.CloseCommand{Password: password}))
	_, err = f.identity.FindWallet(t.Context(), identity.WalletRef{ID: profile.WalletID})
	require.ErrorIs(t, err, identity.ErrWalletNotFound)
}
