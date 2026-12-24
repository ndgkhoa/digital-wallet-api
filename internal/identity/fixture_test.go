package identity_test

import (
	"crypto/ed25519"
	"testing"
	"time"

	"github.com/ndgkhoa/digital-wallet-api/internal/audit"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
	"github.com/ndgkhoa/digital-wallet-api/internal/sample"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"

	"github.com/stretchr/testify/require"
)

const (
	sessionTTL = 30 * 24 * time.Hour
)

// password, pin and policyVersion are every test user's, from the shared sample data.
var (
	password      = sample.Password()
	pin           = sample.PIN()
	policyVersion = sample.Get().PrivacyPolicyVersion
)

type fixture struct {
	database testkit.Database
	db       *postgres.DB
	clock    *testkit.Clock
	ledger   *ledger.Service
	tokens   *identity.AccessTokens
	identity *identity.Service
	audit    *audit.Log
}

func newFixture(tb testing.TB) fixture {
	tb.Helper()
	database := testkit.Postgres(tb)
	db := database.Connect(tb)
	clk := testkit.NewClock(tokenStart)
	ledgerService, err := ledger.NewService(ledger.Deps{DB: db})
	require.NoError(tb, err)
	hasher, err := identity.NewPasswordHasher(fastParams, 4)
	require.NoError(tb, err)
	tokens := newTokens(tb, tokenConfig(map[string]ed25519.PrivateKey{"k1": signingKey(tb)}, "k1"), clk)
	auditLog := testkit.AuditLog(tb, db, clk)
	service, err := identity.NewService(tb.Context(),
		identity.Config{PrivacyPolicyVersion: policyVersion, SessionTTL: sessionTTL},
		identity.Deps{DB: db, Ledger: ledgerService, Hasher: hasher, PINHasher: testPINHasher(tb), AccessTokens: tokens, Audit: auditLog, Clock: clk},
	)
	require.NoError(tb, err)
	return fixture{database: database, db: db, clock: clk, ledger: ledgerService, tokens: tokens, identity: service, audit: auditLog}
}

func (f fixture) register(tb testing.TB, phone string) identity.Profile {
	tb.Helper()
	profile, err := f.identity.Register(tb.Context(), identity.RegisterCommand{
		PhoneNumber: phone, FullName: sample.Get().TestData.CustomerName, Password: password, PrivacyPolicyVersion: policyVersion,
	})
	require.NoError(tb, err)
	return profile
}

func (f fixture) login(tb testing.TB, phone string) identity.Session {
	tb.Helper()
	session, err := f.identity.Login(tb.Context(), identity.LoginCommand{PhoneNumber: phone, Password: password})
	require.NoError(tb, err)
	return session
}
