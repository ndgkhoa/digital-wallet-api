package identity_test

import (
	"crypto/ed25519"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

const (
	policyVersion = "2026-01"
	sessionTTL    = 30 * 24 * time.Hour
	password      = "correct horse battery"
)

type fixture struct {
	database testkit.Database
	db       *postgres.DB
	clock    *testkit.Clock
	ledger   *ledger.Service
	tokens   *identity.AccessTokens
	identity *identity.Service
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	database := testkit.Postgres(t)
	db := database.Connect(t)
	clk := testkit.NewClock(tokenStart)
	ledgerService, err := ledger.NewService(ledger.Deps{DB: db})
	require.NoError(t, err)
	hasher, err := identity.NewPasswordHasher(fastParams, 4)
	require.NoError(t, err)
	tokens := newTokens(t, tokenConfig(map[string]ed25519.PrivateKey{"k1": signingKey(t)}, "k1"), clk)
	service, err := identity.NewService(t.Context(),
		identity.Config{PrivacyPolicyVersion: policyVersion, SessionTTL: sessionTTL},
		identity.Deps{DB: db, Ledger: ledgerService, Hasher: hasher, PINHasher: testPINHasher(t), AccessTokens: tokens, Clock: clk},
	)
	require.NoError(t, err)
	return fixture{database: database, db: db, clock: clk, ledger: ledgerService, tokens: tokens, identity: service}
}

func (f fixture) register(t *testing.T, phone string) identity.Profile {
	t.Helper()
	profile, err := f.identity.Register(t.Context(), identity.RegisterCommand{
		PhoneNumber: phone, FullName: "Nguyễn Văn An", Password: password, PrivacyPolicyVersion: policyVersion,
	})
	require.NoError(t, err)
	return profile
}

func (f fixture) login(t *testing.T, phone string) identity.Session {
	t.Helper()
	session, err := f.identity.Login(t.Context(), identity.LoginCommand{PhoneNumber: phone, Password: password})
	require.NoError(t, err)
	return session
}
