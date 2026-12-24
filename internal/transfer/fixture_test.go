package transfer_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/jobs"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/limits"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
	"github.com/ndgkhoa/digital-wallet-api/internal/sample"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
	"github.com/ndgkhoa/digital-wallet-api/internal/transfer"
)

const (
	leaseTTL = 30 * time.Second
)

// password and pin are every test user's, from the shared sample data.
var (
	password = sample.Password()
	pin      = sample.PIN()
)

// start is 10:00 in Ho Chi Minh City on a Monday.
var start = time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC)

var (
	fees         = transfer.PercentageFee{BasisPoints: 50, Min: 1_000, Max: 10_000}
	walletLimits = limits.Limits{PerTransaction: 20_000_000, Daily: 50_000_000, Monthly: 100_000_000}
)

type fixture struct {
	ownerURL  string
	db        *postgres.DB
	clock     *testkit.Clock
	ledger    *ledger.Service
	identity  *identity.Service
	keys      *idempotency.Keys
	transfers *transfer.Service
}

type user struct {
	id     uuid.UUID
	phone  string
	wallet identity.Wallet
}

func newFixture(tb testing.TB) fixture {
	tb.Helper()
	database := testkit.Postgres(tb)
	db := database.Connect(tb)
	clk := testkit.NewClock(start)
	ledgerService, err := ledger.NewService(ledger.Deps{DB: db})
	require.NoError(tb, err)
	hasher, err := identity.NewPasswordHasher(identity.Argon2Params{MemoryKiB: 64, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32}, 4)
	require.NoError(tb, err)
	pins, err := identity.NewPINHasher(map[string][]byte{"p1": bytes.Repeat([]byte{1}, 32)}, "p1", identity.Argon2Params{MemoryKiB: 64, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32})
	require.NoError(tb, err)
	_, signingKey, err := ed25519.GenerateKey(nil)
	require.NoError(tb, err)
	tokens, err := identity.NewAccessTokens(identity.TokenConfig{
		Issuer: "wallet", Audience: "wallet", TTL: 15 * time.Minute, Keys: map[string]ed25519.PrivateKey{"k1": signingKey}, ActiveKeyID: "k1",
	}, clk)
	require.NoError(tb, err)
	identityService, err := identity.NewService(tb.Context(),
		identity.Config{PrivacyPolicyVersion: sample.Get().PrivacyPolicyVersion, SessionTTL: 24 * time.Hour},
		identity.Deps{DB: db, Ledger: ledgerService, Hasher: hasher, PINHasher: pins, AccessTokens: tokens, Audit: testkit.AuditLog(tb, db, clk), Clock: clk},
	)
	require.NoError(tb, err)
	keys, err := idempotency.NewKeys(db, clk, leaseTTL)
	require.NoError(tb, err)
	calendar, err := clock.NewCalendar("Asia/Ho_Chi_Minh")
	require.NoError(tb, err)
	checker, err := limits.NewChecker(walletLimits, calendar)
	require.NoError(tb, err)
	riverClient, err := jobs.NewClient(db.Pool(), slog.New(slog.DiscardHandler), jobs.Config{}, jobs.Workers{})
	require.NoError(tb, err)
	transfers, err := transfer.NewService(
		transfer.Config{Fees: fees, Limits: checker, MaxAmount: 1_000_000_000_000},
		transfer.Deps{DB: db, Ledger: ledgerService, Identity: identityService, Keys: keys, Events: jobs.NewEvents(riverClient), Clock: clk},
	)
	require.NoError(tb, err)
	return fixture{ownerURL: database.OwnerURL, db: db, clock: clk, ledger: ledgerService, identity: identityService, keys: keys, transfers: transfers}
}

// user registers a customer with a PIN and deposits balance into their wallet.
func (f fixture) user(tb testing.TB, phone string, balance int64) user {
	tb.Helper()
	profile, err := f.identity.Register(tb.Context(), identity.RegisterCommand{
		PhoneNumber: phone, FullName: sample.Get().TestData.CustomerName, Password: password, PrivacyPolicyVersion: sample.Get().PrivacyPolicyVersion,
	})
	require.NoError(tb, err)
	actor := identity.Actor{UserID: profile.UserID, SessionID: ids.New(), Role: identity.RoleCustomer}
	require.NoError(tb, f.identity.SetPIN(tb.Context(), actor, identity.SetPINCommand{Password: password, PIN: pin}))
	wallet, err := f.identity.WalletOf(tb.Context(), profile.UserID)
	require.NoError(tb, err)
	if balance > 0 {
		f.post(tb, "deposit", ledger.Debit(f.system(tb, ledger.Shard(ledger.BankSettlement, wallet.AccountID)), vnd(tb, balance)), ledger.Credit(wallet.AccountID, vnd(tb, balance)))
	}
	return user{id: profile.UserID, phone: phone, wallet: wallet}
}

func (f fixture) post(tb testing.TB, kind string, postings ...ledger.Posting) {
	tb.Helper()
	entry, err := ledger.NewEntry(ids.New(), kind, ids.New().String(), postings...)
	require.NoError(tb, err)
	require.NoError(tb, f.db.InTx(tb.Context(), func(tx pgx.Tx) error {
		_, err := f.ledger.Post(tb.Context(), tx, entry)
		return err
	}))
}

func (f fixture) system(tb testing.TB, code ledger.SystemAccount) uuid.UUID {
	tb.Helper()
	account, err := f.ledger.SystemAccount(tb.Context(), code, money.VND)
	require.NoError(tb, err)
	return account.ID()
}

func (f fixture) balance(tb testing.TB, accountID uuid.UUID) int64 {
	tb.Helper()
	account, err := f.ledger.Account(tb.Context(), accountID)
	require.NoError(tb, err)
	balance, err := account.Balance()
	require.NoError(tb, err)
	return balance.Minor()
}

func (f fixture) requireLedgerConsistent(tb testing.TB) {
	tb.Helper()
	report, err := f.ledger.Verify(tb.Context())
	require.NoError(tb, err)
	require.True(tb, report.OK(), "%+v", report)
}

func vnd(tb testing.TB, minor int64) money.Amount {
	tb.Helper()
	a, err := money.New(minor, money.VND)
	require.NoError(tb, err)
	return a
}

func send(tb testing.TB, from, to user, amount int64, key string) transfer.SendCommand {
	tb.Helper()
	return transfer.SendCommand{
		SenderID: from.id, IdempotencyKey: key, PIN: pin,
		Recipient: identity.WalletRef{PhoneNumber: to.phone}, Amount: vnd(tb, amount),
	}
}

func newKey() string {
	return ids.New().String()
}

// events counts transfer.completed jobs, the events recorded with completed transfers.
func (f fixture) events(tb testing.TB) int {
	tb.Helper()
	var n int
	require.NoError(tb, f.db.Pool().QueryRow(tb.Context(), "SELECT count(*) FROM river_job WHERE kind = 'transfer.completed'").Scan(&n))
	return n
}

// asOwner runs SQL as the schema owner, to break or heal what the app role can do.
func (f fixture) asOwner(tb testing.TB, statements ...string) {
	tb.Helper()
	conn, err := pgx.Connect(tb.Context(), f.ownerURL)
	require.NoError(tb, err)
	tb.Cleanup(func() { _ = conn.Close(context.Background()) })
	for _, sql := range statements {
		_, err = conn.Exec(tb.Context(), sql)
		require.NoError(tb, err)
	}
}

// failInserts makes every insert into table fail, as a broken disk or a full table would.
func (f fixture) failInserts(tb testing.TB, table string) {
	tb.Helper()
	f.asOwner(tb,
		`CREATE OR REPLACE FUNCTION fail_insert() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected failure'; END $$`,
		"CREATE TRIGGER fail_insert BEFORE INSERT ON "+table+" FOR EACH ROW EXECUTE FUNCTION fail_insert()",
	)
}

func (f fixture) healInserts(tb testing.TB, table string) {
	tb.Helper()
	f.asOwner(tb, "DROP TRIGGER fail_insert ON "+table)
}

// requireKeyFree retries cmd and expects a fresh attempt: neither in progress nor a stored answer.
func (f fixture) requireKeyFree(tb testing.TB, cmd transfer.SendCommand) {
	tb.Helper()
	result, err := f.transfers.Send(tb.Context(), cmd)
	require.NoError(tb, err)
	require.False(tb, result.Replayed)
}
