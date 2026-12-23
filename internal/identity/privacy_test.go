package identity_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
)

func TestExport_HoldsProfileConsentWalletAndSessions(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	actor := f.actor(t, "0912345678")
	f.login(t, "0912345678")

	export, err := f.identity.Export(t.Context(), actor)

	require.NoError(t, err)
	require.Equal(t, identity.PhoneNumber("+84912345678"), export.Profile.PhoneNumber)
	require.Equal(t, policyVersion, export.PrivacyPolicyVersion)
	require.Equal(t, tokenStart, export.ConsentedAt)
	require.Equal(t, export.Profile.WalletID, export.Wallet.ID)
	require.Equal(t, "active", export.Wallet.Status)
	require.Len(t, export.Sessions, 2)
}

func TestClose_PseudonymisesTheUserAndEndsSessions(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	actor := f.actor(t, "0912345678")
	other := f.login(t, "0912345678")
	require.NoError(t, f.identity.SetPIN(t.Context(), actor, identity.SetPINCommand{Password: password, PIN: "482917"}))

	require.ErrorIs(t, f.identity.Close(t.Context(), actor, identity.CloseCommand{Password: "wrong password"}), identity.ErrPasswordIncorrect)
	require.NoError(t, f.identity.Close(t.Context(), actor, identity.CloseCommand{Password: password}))

	profile, err := f.identity.Profile(t.Context(), actor)
	require.NoError(t, err)
	require.Equal(t, identity.UserClosed, profile.Status)
	require.Empty(t, profile.PhoneNumber)
	require.Equal(t, "Closed user", profile.FullName)
	_, err = f.identity.Login(t.Context(), identity.LoginCommand{PhoneNumber: "0912345678", Password: password})
	require.ErrorIs(t, err, identity.ErrInvalidCredentials)
	_, err = f.identity.Refresh(t.Context(), other.RefreshToken)
	require.ErrorIs(t, err, identity.ErrInvalidRefreshToken)
	var pinHash string
	require.NoError(t, f.db.Pool().QueryRow(t.Context(), "SELECT pin_hash FROM transaction_pins WHERE user_id = $1", actor.UserID).Scan(&pinHash))
	require.Equal(t, "!", pinHash)
	require.ErrorIs(t, f.identity.Close(t.Context(), actor, identity.CloseCommand{Password: password}), identity.ErrUserNotFound)
	f.register(t, "0912345678")
}

func TestClose_RefusesAWalletWithMoney(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	actor := f.actor(t, "0912345678")
	profile, err := f.identity.Profile(t.Context(), actor)
	require.NoError(t, err)
	f.deposit(t, profile.WalletID, 50_000)

	err = f.identity.Close(t.Context(), actor, identity.CloseCommand{Password: password})

	require.ErrorIs(t, err, identity.ErrBalanceNotZero)
}

func (f fixture) deposit(tb testing.TB, walletID uuid.UUID, minor int64) {
	tb.Helper()
	var accountID uuid.UUID
	require.NoError(tb, f.db.Pool().QueryRow(tb.Context(), "SELECT account_id FROM wallets WHERE id = $1", walletID).Scan(&accountID))
	f.credit(tb, accountID, minor)
}

func (f fixture) credit(tb testing.TB, accountID uuid.UUID, minor int64) {
	tb.Helper()
	bank, err := f.ledger.SystemAccount(tb.Context(), ledger.Shard(ledger.BankSettlement, accountID), money.VND)
	require.NoError(tb, err)
	amount, err := money.New(minor, money.VND)
	require.NoError(tb, err)
	entry, err := ledger.NewEntry(ids.New(), "deposit", ids.New().String(), ledger.Debit(bank.ID(), amount), ledger.Credit(accountID, amount))
	require.NoError(tb, err)
	require.NoError(tb, f.db.InTx(tb.Context(), func(tx pgx.Tx) error {
		_, err := f.ledger.Post(tb.Context(), tx, entry)
		return err
	}))
}
