package transfer_test

import (
	"bytes"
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
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
	"github.com/ndgkhoa/digital-wallet-api/internal/transfer"
)

const (
	password = "correct horse battery"
	pin      = "482917"
	leaseTTL = 30 * time.Second
)

// start is 10:00 in Ho Chi Minh City on a Monday.
var start = time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC)

var (
	fees   = transfer.PercentageFee{BasisPoints: 50, Min: 1_000, Max: 10_000}
	limits = transfer.Limits{PerTransfer: 20_000_000, Daily: 50_000_000, Monthly: 100_000_000}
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

func newFixture(t *testing.T) fixture {
	t.Helper()
	database := testkit.Postgres(t)
	db := database.Connect(t)
	clk := testkit.NewClock(start)
	ledgerService, err := ledger.NewService(ledger.Deps{DB: db})
	require.NoError(t, err)
	hasher, err := identity.NewPasswordHasher(identity.Argon2Params{MemoryKiB: 64, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32}, 4)
	require.NoError(t, err)
	pins, err := identity.NewPINHasher(map[string][]byte{"p1": bytes.Repeat([]byte{1}, 32)}, "p1")
	require.NoError(t, err)
	_, signingKey, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	tokens, err := identity.NewAccessTokens(identity.TokenConfig{
		Issuer: "wallet", Audience: "wallet", TTL: 15 * time.Minute, Keys: map[string]ed25519.PrivateKey{"k1": signingKey}, ActiveKeyID: "k1",
	}, clk)
	require.NoError(t, err)
	identityService, err := identity.NewService(t.Context(),
		identity.Config{PrivacyPolicyVersion: "2026-01", SessionTTL: 24 * time.Hour},
		identity.Deps{DB: db, Ledger: ledgerService, Hasher: hasher, PINHasher: pins, AccessTokens: tokens, Clock: clk},
	)
	require.NoError(t, err)
	keys, err := idempotency.NewKeys(db, clk, leaseTTL)
	require.NoError(t, err)
	calendar, err := clock.NewCalendar("Asia/Ho_Chi_Minh")
	require.NoError(t, err)
	riverClient, err := jobs.NewClient(db.Pool(), slog.New(slog.DiscardHandler), jobs.Config{})
	require.NoError(t, err)
	transfers, err := transfer.NewService(
		transfer.Config{Fees: fees, Limits: limits, MaxAmount: 1_000_000_000_000, Calendar: calendar},
		transfer.Deps{DB: db, Ledger: ledgerService, Identity: identityService, Keys: keys, Events: jobs.NewEvents(riverClient), Clock: clk},
	)
	require.NoError(t, err)
	return fixture{ownerURL: database.OwnerURL, db: db, clock: clk, ledger: ledgerService, identity: identityService, keys: keys, transfers: transfers}
}

// user registers a customer with a PIN and deposits balance into their wallet.
func (f fixture) user(t *testing.T, phone string, balance int64) user {
	t.Helper()
	profile, err := f.identity.Register(t.Context(), identity.RegisterCommand{
		PhoneNumber: phone, FullName: "Khách hàng", Password: password, PrivacyPolicyVersion: "2026-01",
	})
	require.NoError(t, err)
	actor := identity.Actor{UserID: profile.UserID, SessionID: ids.New(), Role: identity.RoleCustomer}
	require.NoError(t, f.identity.SetPIN(t.Context(), actor, identity.SetPINCommand{Password: password, PIN: pin}))
	wallet, err := f.identity.WalletOf(t.Context(), profile.UserID)
	require.NoError(t, err)
	if balance > 0 {
		f.post(t, "deposit", ledger.Debit(f.system(t, ledger.BankSettlement), vnd(t, balance)), ledger.Credit(wallet.AccountID, vnd(t, balance)))
	}
	return user{id: profile.UserID, phone: phone, wallet: wallet}
}

func (f fixture) post(t *testing.T, kind string, postings ...ledger.Posting) {
	t.Helper()
	entry, err := ledger.NewEntry(ids.New(), kind, ids.New().String(), postings...)
	require.NoError(t, err)
	require.NoError(t, f.db.InTx(t.Context(), func(tx pgx.Tx) error {
		_, err := f.ledger.Post(t.Context(), tx, entry)
		return err
	}))
}

func (f fixture) system(t *testing.T, code ledger.SystemAccount) uuid.UUID {
	t.Helper()
	account, err := f.ledger.SystemAccount(t.Context(), code, money.VND)
	require.NoError(t, err)
	return account.ID()
}

func (f fixture) balance(t *testing.T, accountID uuid.UUID) int64 {
	t.Helper()
	account, err := f.ledger.Account(t.Context(), accountID)
	require.NoError(t, err)
	balance, err := account.Balance()
	require.NoError(t, err)
	return balance.Minor()
}

func (f fixture) requireLedgerConsistent(t *testing.T) {
	t.Helper()
	report, err := f.ledger.Verify(t.Context())
	require.NoError(t, err)
	require.True(t, report.OK(), "%+v", report)
}

func vnd(t *testing.T, minor int64) money.Amount {
	t.Helper()
	a, err := money.New(minor, money.VND)
	require.NoError(t, err)
	return a
}

func send(t *testing.T, from, to user, amount int64, key string) transfer.SendCommand {
	t.Helper()
	return transfer.SendCommand{
		SenderID: from.id, IdempotencyKey: key, PIN: pin,
		Recipient: identity.WalletRef{PhoneNumber: to.phone}, Amount: vnd(t, amount),
	}
}

func newKey() string {
	return ids.New().String()
}

// events counts transfer.completed jobs, the events recorded with completed transfers.
func (f fixture) events(t *testing.T) int {
	t.Helper()
	var n int
	require.NoError(t, f.db.Pool().QueryRow(t.Context(), "SELECT count(*) FROM river_job WHERE kind = 'transfer.completed'").Scan(&n))
	return n
}

// revoke takes a privilege from the app role, so its queries on table fail.
func (f fixture) revoke(t *testing.T, privilege, table string) {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), f.ownerURL)
	require.NoError(t, err)
	defer func() { _ = conn.Close(t.Context()) }()
	_, err = conn.Exec(t.Context(), "REVOKE "+privilege+" ON "+table+" FROM wallet_app")
	require.NoError(t, err)
}

// failInserts makes every insert into table fail, as a broken disk or a full table would.
func (f fixture) failInserts(t *testing.T, table string) {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), f.ownerURL)
	require.NoError(t, err)
	defer func() { _ = conn.Close(t.Context()) }()
	_, err = conn.Exec(t.Context(), `CREATE FUNCTION fail_insert() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'injected failure'; END $$`)
	require.NoError(t, err)
	_, err = conn.Exec(t.Context(), "CREATE TRIGGER fail_insert BEFORE INSERT ON "+table+" FOR EACH ROW EXECUTE FUNCTION fail_insert()")
	require.NoError(t, err)
}
