package reconcile_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/audit"
	"github.com/ndgkhoa/digital-wallet-api/internal/bank"
	"github.com/ndgkhoa/digital-wallet-api/internal/banksim"
	"github.com/ndgkhoa/digital-wallet-api/internal/funding"
	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/jobs"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/limits"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
	"github.com/ndgkhoa/digital-wallet-api/internal/reconcile"
	"github.com/ndgkhoa/digital-wallet-api/internal/sample"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

const (
	zone = "Asia/Ho_Chi_Minh"
)

// password and pin are every test user's, from the shared sample data.
var (
	password = sample.Password()
	pin      = sample.PIN()
)

// start is 10:00 in Ho Chi Minh City on 21 December 2026, the business date day.
var start = time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC)

var lightArgon2 = identity.Argon2Params{MemoryKiB: 64, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32}

type fixture struct {
	ownerURL    string
	db          *postgres.DB
	clock       *testkit.Clock
	ledger      *ledger.Service
	identity    *identity.Service
	bank        *banksim.Bank
	faults      *atomic.Value
	deposits    *funding.Deposits
	withdrawals *funding.Withdrawals
	payouts     *funding.Payouts
	audit       *audit.Log
	service     *reconcile.Service
	staffCount  *atomic.Int64
}

type customer struct {
	id     uuid.UUID
	wallet identity.Wallet
}

// newFixture runs the real funding flows against the simulated bank, its faults set per call.
func newFixture(tb testing.TB) fixture {
	tb.Helper()
	database := testkit.Postgres(tb)
	db := database.Connect(tb)
	clk := testkit.NewClock(start)
	calendar, err := clock.NewCalendar(zone)
	require.NoError(tb, err)
	ledgerService, err := ledger.NewService(ledger.Deps{DB: db})
	require.NoError(tb, err)
	f := fixture{ownerURL: database.OwnerURL, db: db, clock: clk, ledger: ledgerService, faults: &atomic.Value{}, staffCount: &atomic.Int64{}}
	f.faults.Store("")
	f.identity = newIdentity(tb, db, ledgerService, clk)

	f.bank = banksim.New(clk, calendar.Location())
	sim := banksim.NewServer(f.bank, banksim.Config{CallbackURL: "http://127.0.0.1:1", Secret: []byte("s"), SettleAfter: time.Hour}, clk, slog.New(slog.DiscardHandler))
	handler := sim.Handler()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set(banksim.FaultHeader, f.faults.Load().(string))
		handler.ServeHTTP(w, r)
	}))
	tb.Cleanup(func() { server.Close(); sim.Close() })
	cfg := bank.Defaults(server.URL)
	cfg.BackoffMin, cfg.BackoffMax = time.Millisecond, 5*time.Millisecond
	client, err := bank.NewClient(cfg, prometheus.NewRegistry(), slog.New(slog.DiscardHandler))
	require.NoError(tb, err)

	f.newFunding(tb, client, calendar)
	keys, err := idempotency.NewKeys(db, clk, 30*time.Second)
	require.NoError(tb, err)
	f.audit, err = audit.NewLog(db, clk)
	require.NoError(tb, err)
	f.service, err = reconcile.NewService(reconcile.Deps{
		DB: db, Ledger: ledgerService, Bank: client, Audit: f.audit, Keys: keys, Calendar: calendar, Clock: clk,
	})
	require.NoError(tb, err)
	return f
}

func (f *fixture) newFunding(tb testing.TB, client *bank.Client, calendar clock.Calendar) {
	tb.Helper()
	accounts, err := funding.NewAccountCipher(map[string][]byte{"a1": bytes.Repeat([]byte{2}, 32)}, "a1", bytes.Repeat([]byte{3}, 32))
	require.NoError(tb, err)
	wallets, err := identity.NewWallets(f.db)
	require.NoError(tb, err)
	f.deposits, err = funding.NewDeposits(funding.DepositsDeps{DB: f.db, Ledger: f.ledger, Wallets: wallets, Bank: client, Clock: f.clock})
	require.NoError(tb, err)
	f.payouts, err = funding.NewPayouts(funding.PayoutsDeps{DB: f.db, Ledger: f.ledger, Bank: client, Accounts: accounts, Clock: f.clock})
	require.NoError(tb, err)
	riverClient, err := jobs.NewClient(f.db.Pool(), slog.New(slog.DiscardHandler), jobs.Config{}, jobs.Workers{Payouts: f.payouts})
	require.NoError(tb, err)
	keys, err := idempotency.NewKeys(f.db, f.clock, 30*time.Second)
	require.NoError(tb, err)
	checker, err := limits.NewChecker(limits.Limits{PerTransaction: 20_000_000, Daily: 50_000_000, Monthly: 100_000_000}, calendar)
	require.NoError(tb, err)
	f.withdrawals, err = funding.NewWithdrawals(
		funding.WithdrawalsConfig{MaxAmount: 1_000_000_000_000, Limits: checker},
		funding.WithdrawalsDeps{DB: f.db, Ledger: f.ledger, Identity: f.identity, Keys: keys, Events: jobs.NewEvents(riverClient), Accounts: accounts, Clock: f.clock},
	)
	require.NoError(tb, err)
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
		identity.Config{PrivacyPolicyVersion: sample.Get().PrivacyPolicyVersion, SessionTTL: 24 * time.Hour},
		identity.Deps{DB: db, Ledger: ledgerService, Hasher: hasher, PINHasher: pins, AccessTokens: tokens, Audit: testkit.AuditLog(tb, db, clk), Clock: clk},
	)
	require.NoError(tb, err)
	return service
}

// customer registers a user with a PIN and books balance in their wallet without a bank deposit.
func (f fixture) customer(tb testing.TB, phone string, balance int64) customer {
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
		opening := f.systemID(tb, ledger.DepositsInFlight)
		entry, err := ledger.NewEntry(ids.New(), "opening", ids.New().String(),
			ledger.Debit(opening, vnd(tb, balance)), ledger.Credit(wallet.AccountID, vnd(tb, balance)))
		require.NoError(tb, err)
		require.NoError(tb, f.db.InTx(tb.Context(), func(tx pgx.Tx) error {
			_, err := f.ledger.Post(tb.Context(), tx, entry)
			return err
		}))
	}
	return customer{id: profile.UserID, wallet: wallet}
}

// staff adds an active staff user; the reconciliation only reads their role.
func (f fixture) staff(tb testing.TB, role identity.Role) identity.Actor {
	tb.Helper()
	id := ids.New()
	phone := fmt.Sprintf("+8490%07d", f.staffCount.Add(1))
	_, err := f.db.Pool().Exec(tb.Context(), `INSERT INTO users (id, phone_number, full_name, password_hash, role, privacy_policy_version, consented_at)
		VALUES ($1, $2, $4, 'x', $3, $5, now())`, id, phone, string(role), sample.Get().TestData.StaffName, sample.Get().PrivacyPolicyVersion)
	require.NoError(tb, err)
	return identity.Actor{UserID: id, SessionID: ids.New(), Role: role}
}

// deposit is money arriving at the bank with faults; confirmed, the ledger books it as a callback would.
func (f fixture) deposit(tb testing.TB, c customer, amount int64, faults banksim.Faults, confirm bool) string {
	tb.Helper()
	reference, err := f.deposits.Reference(tb.Context(), c.wallet.ID)
	require.NoError(tb, err)
	received := f.bank.Deposit(reference, amount, "VND", faults)
	if confirm {
		_, err := f.deposits.Confirm(tb.Context(), received.ID)
		require.NoError(tb, err)
	}
	return received.ID
}

// payout withdraws through the bank with faults and settles it, as the payout job would.
func (f fixture) payout(tb testing.TB, c customer, amount int64, faults string) funding.Withdrawal {
	tb.Helper()
	result, err := f.withdrawals.Withdraw(tb.Context(), funding.WithdrawCommand{
		UserID: c.id, IdempotencyKey: ids.New().String(), PIN: pin, Amount: vnd(tb, amount), AccountNumber: "0123456789",
	})
	require.NoError(tb, err)
	f.faults.Store(faults)
	_, err = f.payouts.Advance(tb.Context(), result.Withdrawal.ID())
	f.faults.Store("")
	require.ErrorIs(tb, err, funding.ErrPayoutProcessing)
	sent, err := f.bank.ByReference(result.Withdrawal.Reference())
	require.NoError(tb, err)
	_, err = f.bank.Settle(sent.ID, banksim.Faults{})
	require.NoError(tb, err)
	settled, err := f.payouts.Advance(tb.Context(), result.Withdrawal.ID())
	require.NoError(tb, err)
	require.Equal(tb, funding.Succeeded, settled.Status())
	return settled
}

func (f fixture) systemID(tb testing.TB, code ledger.SystemAccount) uuid.UUID {
	tb.Helper()
	id, err := f.ledger.SystemAccountID(tb.Context(), code, money.VND)
	require.NoError(tb, err)
	return id
}

func (f fixture) balance(tb testing.TB, code ledger.SystemAccount) int64 {
	tb.Helper()
	account, err := f.ledger.Account(tb.Context(), f.systemID(tb, code))
	require.NoError(tb, err)
	balance, err := account.Balance()
	require.NoError(tb, err)
	return balance.Minor()
}

// fetchAndRun imports the bank's file for date and reconciles it.
func (f fixture) fetchAndRun(tb testing.TB, date time.Time) reconcile.Summary {
	tb.Helper()
	_, err := f.service.Fetch(tb.Context(), date)
	require.NoError(tb, err)
	summary, err := f.service.Run(tb.Context(), date)
	require.NoError(tb, err)
	return summary
}

func (f fixture) breaksOn(tb testing.TB, date time.Time) []reconcile.Break {
	tb.Helper()
	breaks, err := f.service.List(tb.Context(), reconcile.Filter{Date: date, Limit: 100})
	require.NoError(tb, err)
	return breaks
}

func (f fixture) count(tb testing.TB, sql string, args ...any) int {
	tb.Helper()
	var n int
	require.NoError(tb, f.db.Pool().QueryRow(tb.Context(), sql, args...).Scan(&n))
	return n
}

// failOn makes every statement of kind on table fail, as a broken disk would, until heal.
func (f fixture) failOn(tb testing.TB, kind, table string) {
	tb.Helper()
	f.asOwner(tb, `CREATE OR REPLACE FUNCTION fail_statement() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected failure'; END $$`)
	f.asOwner(tb, "CREATE TRIGGER fail_statement BEFORE "+kind+" ON "+table+" FOR EACH ROW EXECUTE FUNCTION fail_statement()")
}

func (f fixture) heal(tb testing.TB, table string) {
	tb.Helper()
	f.asOwner(tb, "DROP TRIGGER fail_statement ON "+table)
}

func (f fixture) asOwner(tb testing.TB, sql string) {
	tb.Helper()
	conn, err := pgx.Connect(tb.Context(), f.ownerURL)
	require.NoError(tb, err)
	defer func() { _ = conn.Close(context.Background()) }()
	_, err = conn.Exec(tb.Context(), sql)
	require.NoError(tb, err)
}

func (f fixture) requireLedgerConsistent(tb testing.TB) {
	tb.Helper()
	report, err := f.ledger.Verify(tb.Context())
	require.NoError(tb, err)
	require.True(tb, report.OK(), "%+v", report)
}

func vnd(tb helperT, minor int64) money.Amount {
	tb.Helper()
	a, err := money.New(minor, money.VND)
	require.NoError(tb, err)
	return a
}
