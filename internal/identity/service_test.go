package identity_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/sample"
)

func TestRegister_CreatesUserWithAnEmptyLiabilityWallet(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	profile := f.register(t, "0912345678")

	require.Equal(t, identity.PhoneNumber("+84912345678"), profile.PhoneNumber)
	require.Equal(t, sample.Get().TestData.CustomerName, profile.FullName)
	require.Equal(t, identity.RoleCustomer, profile.Role)
	require.Equal(t, identity.UserActive, profile.Status)
	var accountID uuid.UUID
	require.NoError(t, f.db.Pool().QueryRow(t.Context(), "SELECT account_id FROM wallets WHERE id = $1", profile.WalletID).Scan(&accountID))
	account, err := f.ledger.Account(t.Context(), accountID)
	require.NoError(t, err)
	require.Equal(t, ledger.Liability, account.Type())
	require.Equal(t, money.VND, account.Currency())
	balance, err := account.Balance()
	require.NoError(t, err)
	require.True(t, balance.IsZero())
}

func TestRegister_Rejects(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.register(t, "+84912345678")
	valid := identity.RegisterCommand{PhoneNumber: "0987654321", FullName: "An", Password: password, PrivacyPolicyVersion: policyVersion}

	tests := []struct {
		name    string
		change  func(*identity.RegisterCommand)
		wantErr error
	}{
		{name: "taken phone number", change: func(c *identity.RegisterCommand) { c.PhoneNumber = "0912345678" }, wantErr: identity.ErrPhoneNumberTaken},
		{name: "landline number", change: func(c *identity.RegisterCommand) { c.PhoneNumber = "0241234567" }, wantErr: identity.ErrInvalidPhoneNumber},
		{name: "password of 14 characters", change: func(c *identity.RegisterCommand) { c.Password = "fourteen-chars" }, wantErr: identity.ErrInvalidRegistration},
		{name: "common password, any case", change: func(c *identity.RegisterCommand) { c.Password = "Demon1Q2W3E4R5T" }, wantErr: identity.ErrPasswordTooCommon},
		{name: "empty name", change: func(c *identity.RegisterCommand) { c.FullName = "" }, wantErr: identity.ErrInvalidRegistration},
		{name: "outdated privacy terms", change: func(c *identity.RegisterCommand) { c.PrivacyPolicyVersion = "2025-01" }, wantErr: identity.ErrPrivacyPolicyOutdated},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cmd := valid
			tt.change(&cmd)

			_, err := f.identity.Register(t.Context(), cmd)

			require.ErrorIs(t, err, tt.wantErr)
		})
	}
}

func TestLogin_IssuesTokensForTheUser(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	profile := f.register(t, "0912345678")

	session := f.login(t, "+84912345678")

	actor, err := f.tokens.Verify(session.AccessToken.Value)
	require.NoError(t, err)
	require.Equal(t, identity.Actor{UserID: profile.UserID, SessionID: session.ID, Role: identity.RoleCustomer}, actor)
	require.Equal(t, tokenStart.Add(sessionTTL), session.ExpiresAt)
	require.NotEmpty(t, session.RefreshToken)
}

func TestLogin_FailsTheSameWayForWrongPasswordAndUnknownPhone(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.register(t, "0912345678")

	tests := []struct {
		name string
		cmd  identity.LoginCommand
	}{
		{name: "wrong password", cmd: identity.LoginCommand{PhoneNumber: "0912345678", Password: "wrong password"}},
		{name: "unknown phone number", cmd: identity.LoginCommand{PhoneNumber: "0987654321", Password: password}},
		{name: "not a phone number", cmd: identity.LoginCommand{PhoneNumber: "not a phone", Password: password}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := f.identity.Login(t.Context(), tt.cmd)

			require.ErrorIs(t, err, identity.ErrInvalidCredentials)
		})
	}
}

func TestRefresh_RotatesTheRefreshToken(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.register(t, "0912345678")
	first := f.login(t, "0912345678")
	f.clock.Advance(time.Hour)

	second, err := f.identity.Refresh(t.Context(), first.RefreshToken)
	require.NoError(t, err)

	require.Equal(t, first.ID, second.ID)
	require.Equal(t, first.ExpiresAt, second.ExpiresAt)
	require.NotEqual(t, first.RefreshToken, second.RefreshToken)
	require.Equal(t, tokenStart.Add(time.Hour+15*time.Minute), second.AccessToken.ExpiresAt)
	_, err = f.identity.Refresh(t.Context(), second.RefreshToken)
	require.NoError(t, err)
}

func TestRefresh_ReusingAnOldTokenRevokesTheWholeSession(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.register(t, "0912345678")
	stolen := f.login(t, "0912345678")
	legitimate, err := f.identity.Refresh(t.Context(), stolen.RefreshToken)
	require.NoError(t, err)

	_, err = f.identity.Refresh(t.Context(), stolen.RefreshToken)
	require.ErrorIs(t, err, identity.ErrRefreshTokenReused)

	_, err = f.identity.Refresh(t.Context(), legitimate.RefreshToken)
	require.ErrorIs(t, err, identity.ErrInvalidRefreshToken)
	other := f.login(t, "0912345678")
	_, err = f.identity.Refresh(t.Context(), other.RefreshToken)
	require.NoError(t, err, "other sessions of the user stay valid")
}

func TestRefresh_Rejects(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.register(t, "0912345678")

	_, err := f.identity.Refresh(t.Context(), "made-up")
	require.ErrorIs(t, err, identity.ErrInvalidRefreshToken)

	loggedOut := f.login(t, "0912345678")
	actor, err := f.tokens.Verify(loggedOut.AccessToken.Value)
	require.NoError(t, err)
	require.NoError(t, f.identity.Logout(t.Context(), actor))
	_, err = f.identity.Refresh(t.Context(), loggedOut.RefreshToken)
	require.ErrorIs(t, err, identity.ErrInvalidRefreshToken)

	expired := f.login(t, "0912345678")
	f.clock.Advance(sessionTTL)
	_, err = f.identity.Refresh(t.Context(), expired.RefreshToken)
	require.ErrorIs(t, err, identity.ErrInvalidRefreshToken)
}

func TestRefresh_ConcurrentUseOfOneTokenSucceedsOnce(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.register(t, "0912345678")
	session := f.login(t, "0912345678")

	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := f.identity.Refresh(t.Context(), session.RefreshToken)
			results <- err
		}()
	}
	errs := []error{<-results, <-results}
	require.Len(t, filterNil(errs), 1)
	require.Contains(t, errs, identity.ErrRefreshTokenReused)
}

func filterNil(errs []error) []error {
	var out []error
	for _, err := range errs {
		if err != nil {
			out = append(out, err)
		}
	}
	return out
}
