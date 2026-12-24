package funding_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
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
	"github.com/ndgkhoa/digital-wallet-api/internal/sample"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
	"github.com/ndgkhoa/digital-wallet-api/internal/transfer"
)

const (
	accountNumber = "0123456789"
)

// password and pin are every test user's, from the shared sample data.
var (
	password = sample.Password()
	pin      = sample.PIN()
)

// start is 10:00 in Ho Chi Minh City on a Monday.
var start = time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC)

var lightArgon2 = identity.Argon2Params{MemoryKiB: 64, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32}

type fixture struct {
	ownerURL    string
	db          *postgres.DB
	clock       *testkit.Clock
	ledger      *ledger.Service
	identity    *identity.Service
	bank        *banksim.Bank
	bankURL     string
	faults      *atomic.Value
	bankCalls   *atomic.Int64
	deposits    *funding.Deposits
	inbox       *funding.Inbox
	withdrawals *funding.Withdrawals
	payouts     *funding.Payouts
	accounts    *funding.AccountCipher
}

type customer struct {
	id     uuid.UUID
	wallet identity.Wallet
}

// newFixture puts the simulated bank behind the real client, faults per test.
func newFixture(tb testing.TB) fixture {
	tb.Helper()
	database := testkit.Postgres(tb)
	db := database.Connect(tb)
	clk := testkit.NewClock(start)
	ledgerService, err := ledger.NewService(ledger.Deps{DB: db})
	require.NoError(tb, err)
	f := fixture{ownerURL: database.OwnerURL, db: db, clock: clk, ledger: ledgerService, faults: &atomic.Value{}, bankCalls: &atomic.Int64{}}
	f.identity = newIdentity(tb, db, ledgerService, clk)
	f.faults.Store("")

	f.bank = banksim.New(clk, time.UTC)
	sim := banksim.NewServer(f.bank, banksim.Config{CallbackURL: "http://127.0.0.1:1", Secret: []byte("s"), SettleAfter: time.Hour}, clk, slog.New(slog.DiscardHandler))
	handler := sim.Handler()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set(banksim.FaultHeader, f.faults.Load().(string))
		f.bankCalls.Add(1)
		handler.ServeHTTP(w, r)
	}))
	tb.Cleanup(func() { server.Close(); sim.Close() })
	f.bankURL = server.URL
	client := newBankClient(tb, server.URL)

	f.accounts = newAccounts(tb)
	wallets, err := identity.NewWallets(db)
	require.NoError(tb, err)
	f.deposits, err = funding.NewDeposits(funding.DepositsDeps{DB: db, Ledger: ledgerService, Wallets: wallets, Bank: client, Clock: clk})
	require.NoError(tb, err)
	f.payouts = f.newPayouts(tb, client)
	riverClient, err := jobs.NewClient(db.Pool(), slog.New(slog.DiscardHandler), jobs.Config{}, jobs.Workers{Deposits: f.deposits, Payouts: f.payouts})
	require.NoError(tb, err)
	events := jobs.NewEvents(riverClient)
	f.inbox, err = funding.NewInbox(funding.InboxDeps{DB: db, Events: events, Clock: clk})
	require.NoError(tb, err)
	keys, err := idempotency.NewKeys(db, clk, 30*time.Second)
	require.NoError(tb, err)
	calendar, err := clock.NewCalendar("Asia/Ho_Chi_Minh")
	require.NoError(tb, err)
	checker, err := limits.NewChecker(limits.Limits{PerTransaction: 20_000_000, Daily: 50_000_000, Monthly: 100_000_000}, calendar)
	require.NoError(tb, err)
	f.withdrawals, err = funding.NewWithdrawals(
		funding.WithdrawalsConfig{MaxAmount: 1_000_000_000_000, Limits: checker},
		funding.WithdrawalsDeps{DB: db, Ledger: ledgerService, Identity: f.identity, Keys: keys, Events: events, Accounts: f.accounts, Clock: clk},
	)
	require.NoError(tb, err)
	return f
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

// newBankClient uses short timeouts, so a bank that is down fails the test fast.
func newBankClient(tb testing.TB, url string) *bank.Client {
	tb.Helper()
	cfg := bank.Defaults(url)
	cfg.ConnectTimeout, cfg.AttemptTimeout, cfg.BackoffMin, cfg.BackoffMax = time.Second, 2*time.Second, time.Millisecond, 5*time.Millisecond
	client, err := bank.NewClient(cfg, prometheus.NewRegistry(), slog.New(slog.DiscardHandler))
	require.NoError(tb, err)
	return client
}

func newAccounts(tb testing.TB) *funding.AccountCipher {
	tb.Helper()
	accounts, err := funding.NewAccountCipher(map[string][]byte{"a1": bytes.Repeat([]byte{2}, 32)}, "a1", bytes.Repeat([]byte{3}, 32))
	require.NoError(tb, err)
	return accounts
}

func (f fixture) newPayouts(tb testing.TB, client funding.BankPayouts) *funding.Payouts {
	tb.Helper()
	payouts, err := funding.NewPayouts(funding.PayoutsDeps{DB: f.db, Ledger: f.ledger, Bank: client, Accounts: f.accounts, Clock: f.clock})
	require.NoError(tb, err)
	return payouts
}

func (f fixture) newDeposits(tb testing.TB, client funding.BankLookup) *funding.Deposits {
	tb.Helper()
	wallets, err := identity.NewWallets(f.db)
	require.NoError(tb, err)
	deposits, err := funding.NewDeposits(funding.DepositsDeps{DB: f.db, Ledger: f.ledger, Wallets: wallets, Bank: client, Clock: f.clock})
	require.NoError(tb, err)
	return deposits
}

func (f fixture) wallet(tb testing.TB, phone string) identity.Wallet {
	tb.Helper()
	return f.customer(tb, phone, 0).wallet
}

// customer registers a user with a PIN and puts balance in their wallet.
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
		entry, err := ledger.NewEntry(ids.New(), "deposit", ids.New().String(),
			ledger.Debit(f.system(tb, ledger.Shard(ledger.BankSettlement, wallet.AccountID)), vnd(tb, balance)), ledger.Credit(wallet.AccountID, vnd(tb, balance)))
		require.NoError(tb, err)
		require.NoError(tb, f.db.InTx(tb.Context(), func(tx pgx.Tx) error {
			_, err := f.ledger.Post(tb.Context(), tx, entry)
			return err
		}))
	}
	return customer{id: profile.UserID, wallet: wallet}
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

// total is the balance of a sharded account: the sum of its rows.
func (f fixture) total(tb testing.TB, base ledger.SystemAccount) int64 {
	tb.Helper()
	var sum int64
	for _, code := range ledger.ShardsOf(base) {
		sum += f.balance(tb, f.system(tb, code))
	}
	return sum
}

// requireShardsEmpty checks each row: mismatched shards cannot cancel out.
func (f fixture) requireShardsEmpty(tb testing.TB, base ledger.SystemAccount) {
	tb.Helper()
	for _, code := range ledger.ShardsOf(base) {
		require.Zero(tb, f.balance(tb, f.system(tb, code)), string(code))
	}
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
	f.failOn(tb, "INSERT", table)
}

func (f fixture) healInserts(tb testing.TB, table string) {
	tb.Helper()
	f.asOwner(tb, "DROP TRIGGER fail_insert ON "+table)
}

// failOn makes every kind of statement on table fail, like a crash there.
func (f fixture) failOn(tb testing.TB, kind, table string) {
	tb.Helper()
	f.asOwner(tb, `CREATE OR REPLACE FUNCTION fail_insert() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected failure'; END $$`)
	f.asOwner(tb, "CREATE TRIGGER fail_insert BEFORE "+kind+" ON "+table+" FOR EACH ROW EXECUTE FUNCTION fail_insert()")
}

func vnd(tb testing.TB, minor int64) money.Amount {
	tb.Helper()
	a, err := money.New(minor, money.VND)
	require.NoError(tb, err)
	return a
}

// settle makes the bank pay a sent payout, or refuse it as account_closed.
func (f fixture) settle(tb testing.TB, w funding.Withdrawal, reject bool) {
	tb.Helper()
	t, err := f.bank.ByReference(w.Reference())
	require.NoError(tb, err)
	_, err = f.bank.Settle(t.ID, banksim.Faults{Reject: reject})
	require.NoError(tb, err)
}

// transferOut sends amount from c to a new customer through the transfer service.
func (f fixture) transferOut(tb testing.TB, c customer, amount int64) {
	tb.Helper()
	recipient := f.customer(tb, "0909999999", 0)
	keys, err := idempotency.NewKeys(f.db, f.clock, 30*time.Second)
	require.NoError(tb, err)
	calendar, err := clock.NewCalendar("Asia/Ho_Chi_Minh")
	require.NoError(tb, err)
	checker, err := limits.NewChecker(limits.Limits{PerTransaction: 20_000_000, Daily: 50_000_000, Monthly: 100_000_000}, calendar)
	require.NoError(tb, err)
	riverClient, err := jobs.NewClient(f.db.Pool(), slog.New(slog.DiscardHandler), jobs.Config{}, jobs.Workers{})
	require.NoError(tb, err)
	transfers, err := transfer.NewService(
		transfer.Config{Fees: transfer.FlatFee{}, Limits: checker, MaxAmount: 1_000_000_000_000},
		transfer.Deps{DB: f.db, Ledger: f.ledger, Identity: f.identity, Keys: keys, Events: jobs.NewEvents(riverClient), Clock: f.clock},
	)
	require.NoError(tb, err)
	_, err = transfers.Send(tb.Context(), transfer.SendCommand{
		SenderID: c.id, IdempotencyKey: ids.New().String(), PIN: pin,
		Recipient: identity.WalletRef{ID: recipient.wallet.ID}, Amount: vnd(tb, amount),
	})
	require.NoError(tb, err)
}
