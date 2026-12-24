package transfer_test

import (
	"bytes"
	"crypto/ed25519"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/jobs"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/limits"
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
	database  testkit.Database
	books     testkit.Ledger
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
	return fixture{database: database, books: testkit.NewLedger(db, ledgerService), db: db, clock: clk, ledger: ledgerService, identity: identityService, keys: keys, transfers: transfers}
}

// user registers a customer with a PIN and deposits balance into their wallet.
func (f fixture) user(tb testing.TB, phone string, balance int64) user {
	tb.Helper()
	c := testkit.NewCustomer(tb, f.identity, phone)
	if balance > 0 {
		f.books.Deposit(tb, c.Wallet.AccountID, balance)
	}
	return user{id: c.ID, phone: phone, wallet: c.Wallet}
}

func send(tb testing.TB, from, to user, amount int64, key string) transfer.SendCommand {
	tb.Helper()
	return transfer.SendCommand{
		SenderID: from.id, IdempotencyKey: key, PIN: pin,
		Recipient: identity.WalletRef{PhoneNumber: to.phone}, Amount: testkit.VND(tb, amount),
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

// requireKeyFree retries cmd and expects a fresh attempt: neither in progress nor a stored answer.
func (f fixture) requireKeyFree(tb testing.TB, cmd transfer.SendCommand) {
	tb.Helper()
	result, err := f.transfers.Send(tb.Context(), cmd)
	require.NoError(tb, err)
	require.False(tb, result.Replayed)
}
