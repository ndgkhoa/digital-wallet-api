package funding_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/bank"
	"github.com/ndgkhoa/digital-wallet-api/internal/banksim"
	"github.com/ndgkhoa/digital-wallet-api/internal/funding"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/jobs"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

// start is 10:00 in Ho Chi Minh City on a Monday.
var start = time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC)

var lightArgon2 = identity.Argon2Params{MemoryKiB: 64, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32}

type fixture struct {
	ownerURL string
	db       *postgres.DB
	ledger   *ledger.Service
	identity *identity.Service
	bank     *banksim.Bank
	deposits *funding.Deposits
	inbox    *funding.Inbox
}

// newFixture puts the simulated bank behind the real client, over HTTP.
func newFixture(tb testing.TB) fixture {
	tb.Helper()
	database := testkit.Postgres(tb)
	db := database.Connect(tb)
	clk := testkit.NewClock(start)
	ledgerService, err := ledger.NewService(ledger.Deps{DB: db})
	require.NoError(tb, err)
	identityService := newIdentity(tb, db, ledgerService, clk)

	simulated := banksim.New(clk, time.UTC)
	sim := banksim.NewServer(simulated, banksim.Config{CallbackURL: "http://127.0.0.1:1", Secret: []byte("s"), SettleAfter: time.Hour}, clk, slog.New(slog.DiscardHandler))
	server := httptest.NewServer(sim.Handler())
	tb.Cleanup(func() { server.Close(); sim.Close() })
	deposits := newDeposits(tb, db, ledgerService, clk, server.URL)

	riverClient, err := jobs.NewClient(db.Pool(), slog.New(slog.DiscardHandler), jobs.Config{}, jobs.Workers{Deposits: deposits})
	require.NoError(tb, err)
	inbox, err := funding.NewInbox(funding.InboxDeps{DB: db, Events: jobs.NewEvents(riverClient), Clock: clk})
	require.NoError(tb, err)
	return fixture{
		ownerURL: database.OwnerURL, db: db, ledger: ledgerService, identity: identityService,
		bank: simulated, deposits: deposits, inbox: inbox,
	}
}

func newIdentity(tb testing.TB, db *postgres.DB, ledgerService *ledger.Service, clk *testkit.Clock) *identity.Service {
	tb.Helper()
	hasher, err := identity.NewPasswordHasher(lightArgon2, 4)
	require.NoError(tb, err)
	pins, err := identity.NewPINHasher(map[string][]byte{"p1": bytes.Repeat([]byte{1}, 32)}, "p1", lightArgon2)
	require.NoError(tb, err)
	_, signingKey, err := ed25519.GenerateKey(nil)
	require.NoError(tb, err)
	tokens, err := identity.NewAccessTokens(identity.TokenConfig{
		Issuer: "wallet", Audience: "wallet", TTL: 15 * time.Minute, Keys: map[string]ed25519.PrivateKey{"k1": signingKey}, ActiveKeyID: "k1",
	}, clk)
	require.NoError(tb, err)
	service, err := identity.NewService(tb.Context(),
		identity.Config{PrivacyPolicyVersion: "2026-01", SessionTTL: 24 * time.Hour},
		identity.Deps{DB: db, Ledger: ledgerService, Hasher: hasher, PINHasher: pins, AccessTokens: tokens, Clock: clk},
	)
	require.NoError(tb, err)
	return service
}

// newDeposits uses short bank timeouts, so a bank that is down fails the test fast.
func newDeposits(tb testing.TB, db *postgres.DB, ledgerService *ledger.Service, clk *testkit.Clock, bankURL string) *funding.Deposits {
	tb.Helper()
	cfg := bank.Defaults(bankURL)
	cfg.ConnectTimeout, cfg.AttemptTimeout = time.Second, 2*time.Second
	client, err := bank.NewClient(cfg, prometheus.NewRegistry(), slog.New(slog.DiscardHandler))
	require.NoError(tb, err)
	wallets, err := identity.NewWallets(db)
	require.NoError(tb, err)
	deposits, err := funding.NewDeposits(funding.DepositsDeps{DB: db, Ledger: ledgerService, Wallets: wallets, Bank: client, Clock: clk})
	require.NoError(tb, err)
	return deposits
}

func (f fixture) wallet(tb testing.TB, phone string) identity.Wallet {
	tb.Helper()
	profile, err := f.identity.Register(tb.Context(), identity.RegisterCommand{
		PhoneNumber: phone, FullName: "Khách hàng", Password: "correct horse battery", PrivacyPolicyVersion: "2026-01",
	})
	require.NoError(tb, err)
	wallet, err := f.identity.WalletOf(tb.Context(), profile.UserID)
	require.NoError(tb, err)
	return wallet
}

func (f fixture) reference(tb testing.TB, wallet identity.Wallet) string {
	tb.Helper()
	reference, err := f.deposits.Reference(tb.Context(), wallet.ID)
	require.NoError(tb, err)
	return reference
}

func (f fixture) balance(tb testing.TB, accountID uuid.UUID) int64 {
	tb.Helper()
	account, err := f.ledger.Account(tb.Context(), accountID)
	require.NoError(tb, err)
	balance, err := account.Balance()
	require.NoError(tb, err)
	return balance.Minor()
}

func (f fixture) system(tb testing.TB, code ledger.SystemAccount) uuid.UUID {
	tb.Helper()
	id, err := f.ledger.SystemAccountID(tb.Context(), code, money.VND)
	require.NoError(tb, err)
	return id
}

func (f fixture) requireLedgerConsistent(tb testing.TB) {
	tb.Helper()
	report, err := f.ledger.Verify(tb.Context())
	require.NoError(tb, err)
	require.True(tb, report.OK(), "%+v", report)
}

func (f fixture) count(tb testing.TB, sql string, args ...any) int {
	tb.Helper()
	var n int
	require.NoError(tb, f.db.Pool().QueryRow(tb.Context(), sql, args...).Scan(&n))
	return n
}

// asOwner runs SQL as the schema owner, for changes the app role may not make.
func (f fixture) asOwner(tb testing.TB, sql string, args ...any) {
	tb.Helper()
	conn, err := pgx.Connect(tb.Context(), f.ownerURL)
	require.NoError(tb, err)
	defer func() { _ = conn.Close(context.Background()) }()
	_, err = conn.Exec(tb.Context(), sql, args...)
	require.NoError(tb, err)
}

// failInserts makes every insert into table fail, as a broken disk or a full table would.
func (f fixture) failInserts(tb testing.TB, table string) {
	tb.Helper()
	f.asOwner(tb, `CREATE OR REPLACE FUNCTION fail_insert() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected failure'; END $$`)
	f.asOwner(tb, "CREATE TRIGGER fail_insert BEFORE INSERT ON "+table+" FOR EACH ROW EXECUTE FUNCTION fail_insert()")
}

func (f fixture) healInserts(tb testing.TB, table string) {
	tb.Helper()
	f.asOwner(tb, "DROP TRIGGER fail_insert ON "+table)
}
