package hold_test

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

	"github.com/ndgkhoa/digital-wallet-api/internal/hold"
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
	"github.com/ndgkhoa/digital-wallet-api/internal/webhook"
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
	ownerURL  string
	webhooks  *webhook.Service
	db        *postgres.DB
	clock     *testkit.Clock
	ledger    *ledger.Service
	identity  *identity.Service
	wallets   *identity.Wallets
	holds     *hold.Service
	approvals *hold.Approvals
}

func newFixture(tb testing.TB) fixture {
	tb.Helper()
	database := testkit.Postgres(tb)
	db := database.Connect(tb)
	clk := testkit.NewClock(start)
	ledgerService, err := ledger.NewService(ledger.Deps{DB: db})
	require.NoError(tb, err)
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
	identityService, err := identity.NewService(tb.Context(),
		identity.Config{PrivacyPolicyVersion: sample.Get().PrivacyPolicyVersion, SessionTTL: 24 * time.Hour},
		identity.Deps{DB: db, Ledger: ledgerService, Hasher: hasher, PINHasher: pins, AccessTokens: tokens, Audit: testkit.AuditLog(tb, db, clk), Clock: clk},
	)
	require.NoError(tb, err)
	wallets, err := identity.NewWallets(db)
	require.NoError(tb, err)
	keys, err := idempotency.NewKeys(db, clk, 30*time.Second)
	require.NoError(tb, err)
	calendar, err := clock.NewCalendar("Asia/Ho_Chi_Minh")
	require.NoError(tb, err)
	checker, err := limits.NewChecker(limits.Limits{PerTransaction: 20_000_000, Daily: 50_000_000, Monthly: 100_000_000}, calendar)
	require.NoError(tb, err)
	late := &jobs.LateEvents{}
	webhooks := testkit.Webhooks(tb, db, clk, late, webhook.SenderConfig{})
	riverClient, err := jobs.NewClient(db.Pool(), slog.New(slog.DiscardHandler), jobs.Config{}, jobs.Workers{Webhooks: webhooks})
	require.NoError(tb, err)
	late.Attach(riverClient)
	holds, err := hold.NewService(hold.Config{MaxAmount: 1_000_000_000_000, Limits: checker},
		hold.Deps{DB: db, Ledger: ledgerService, Wallets: wallets, Keys: keys, Events: webhooks, Clock: clk})
	require.NoError(tb, err)
	approvals, err := hold.NewApprovals(holds, identityService)
	require.NoError(tb, err)
	return fixture{
		ownerURL: database.OwnerURL, db: db, clock: clk, ledger: ledgerService, identity: identityService, wallets: wallets,
		holds: holds, approvals: approvals, webhooks: webhooks,
	}
}

// customer registers a customer with a PIN and puts balance in their wallet.
func (f fixture) customer(tb testing.TB, phone string, balance int64) identity.Wallet {
	tb.Helper()
	profile, err := f.identity.Register(tb.Context(), identity.RegisterCommand{
		PhoneNumber: phone, FullName: sample.Get().TestData.CustomerName, Password: password, PrivacyPolicyVersion: sample.Get().PrivacyPolicyVersion,
	})
	require.NoError(tb, err)
	wallet, err := f.identity.WalletOf(tb.Context(), profile.UserID)
	require.NoError(tb, err)
	require.NoError(tb, f.identity.SetPIN(tb.Context(), identity.Actor{UserID: profile.UserID, Role: identity.RoleCustomer},
		identity.SetPINCommand{Password: password, PIN: pin}))
	if balance > 0 {
		entry, err := ledger.NewEntry(ids.New(), "deposit", ids.New().String(),
			ledger.Debit(f.system(tb, ledger.Shard(ledger.BankSettlement, wallet.AccountID)), vnd(tb, balance)),
			ledger.Credit(wallet.AccountID, vnd(tb, balance)))
		require.NoError(tb, err)
		require.NoError(tb, f.db.InTx(tb.Context(), func(tx pgx.Tx) error {
			_, err := f.ledger.Post(tb.Context(), tx, entry)
			return err
		}))
	}
	return wallet
}

// merchant registers a merchant that calls with clientIdentity.
func (f fixture) merchant(tb testing.TB, phone, clientIdentity string) identity.Merchant {
	tb.Helper()
	_, err := f.identity.RegisterMerchant(tb.Context(), identity.RegisterCommand{
		PhoneNumber: phone, FullName: sample.Get().TestData.MerchantName, Password: password, PrivacyPolicyVersion: sample.Get().PrivacyPolicyVersion,
	}, clientIdentity)
	require.NoError(tb, err)
	m, err := f.wallets.Merchant(tb.Context(), clientIdentity)
	require.NoError(tb, err)
	return m
}

// authorized holds amount of a new customer's 1,000,000 for a new merchant.
func (f fixture) authorized(tb testing.TB, amount int64) (identity.Wallet, identity.Merchant, hold.Hold) {
	tb.Helper()
	wallet := f.customer(tb, "0901000001", 1_000_000)
	shop := f.merchant(tb, "0902000001", "spiffe://wallet/merchant/shop")
	result, err := f.authorize(tb, authorize(tb, shop, wallet, amount))
	require.NoError(tb, err)
	return wallet, shop, result.Hold
}

// authorization is a merchant asking for a payment and the payer approving it, each with its own key.
type authorization struct {
	Create     hold.CreateCommand
	Payer      identity.Wallet
	ApproveKey string
}

func authorize(tb testing.TB, m identity.Merchant, w identity.Wallet, amount int64) authorization {
	tb.Helper()
	return authorization{
		Create: hold.CreateCommand{Merchant: m, IdempotencyKey: ids.New().String(), Amount: vnd(tb, amount), Description: sample.Get().TestData.PaymentDescription},
		Payer:  w, ApproveKey: ids.New().String(),
	}
}

// authorize runs both steps; running the same authorization again replays both.
func (f fixture) authorize(tb testing.TB, a authorization) (hold.Result, error) {
	tb.Helper()
	created, err := f.holds.Create(tb.Context(), a.Create)
	if err != nil {
		return hold.Result{}, err
	}
	return f.approvals.Approve(tb.Context(), approval(a.Payer, created.Hold, a.ApproveKey))
}

func approval(w identity.Wallet, h hold.Hold, key string) hold.ApproveCommand {
	return hold.ApproveCommand{UserID: w.UserID, IdempotencyKey: key, PIN: pin, PaymentID: h.ID()}
}

func change(tb testing.TB, m identity.Merchant, h hold.Hold, amount int64) hold.ChangeCommand {
	tb.Helper()
	cmd := hold.ChangeCommand{Merchant: m, IdempotencyKey: ids.New().String(), HoldID: h.ID()}
	if amount > 0 {
		cmd.Amount = vnd(tb, amount)
	}
	return cmd
}

func (f fixture) balance(tb testing.TB, accountID uuid.UUID) int64 {
	tb.Helper()
	account, err := f.ledger.Account(tb.Context(), accountID)
	require.NoError(tb, err)
	balance, err := account.Balance()
	require.NoError(tb, err)
	return balance.Minor()
}

// merchantBalance adds the wallet's own account to its receipt accounts, as the merchant's balance.
func (f fixture) merchantBalance(tb testing.TB, m identity.Merchant) int64 {
	tb.Helper()
	receipts, err := f.wallets.ReceiptAccounts(tb.Context(), m.Wallet.AccountID)
	require.NoError(tb, err)
	require.Len(tb, receipts, ledger.Shards)
	total := f.balance(tb, m.Wallet.AccountID)
	for _, id := range receipts {
		total += f.balance(tb, id)
	}
	return total
}

func (f fixture) system(tb testing.TB, code ledger.SystemAccount) uuid.UUID {
	tb.Helper()
	id, err := f.ledger.SystemAccountID(tb.Context(), code, money.VND)
	require.NoError(tb, err)
	return id
}

// requireHoldsEmpty checks each holds row, so mismatched shards cannot cancel out.
func (f fixture) requireHoldsEmpty(tb testing.TB) {
	tb.Helper()
	for _, code := range ledger.ShardsOf(ledger.Holds) {
		require.Zero(tb, f.balance(tb, f.system(tb, code)), string(code))
	}
}

func (f fixture) requireLedgerConsistent(tb testing.TB) {
	tb.Helper()
	report, err := f.ledger.Verify(tb.Context())
	require.NoError(tb, err)
	require.True(tb, report.OK(), "%+v", report)
}

func (f fixture) entries(tb testing.TB) int {
	tb.Helper()
	var n int
	require.NoError(tb, f.db.Pool().QueryRow(tb.Context(), "SELECT count(*) FROM journal_entries WHERE kind LIKE 'hold_%'").Scan(&n))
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

func vnd(tb testing.TB, minor int64) money.Amount {
	tb.Helper()
	a, err := money.New(minor, money.VND)
	require.NoError(tb, err)
	return a
}

// failOn makes every statement of kind on table fail, like a crash at that step.
func (f fixture) failOn(tb testing.TB, kind, table string) {
	tb.Helper()
	f.asOwner(tb, `CREATE OR REPLACE FUNCTION fail_insert() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected failure'; END $$`)
	f.asOwner(tb, "CREATE TRIGGER fail_insert BEFORE "+kind+" ON "+table+" FOR EACH ROW EXECUTE FUNCTION fail_insert()")
}

func (f fixture) heal(tb testing.TB, table string) {
	tb.Helper()
	f.asOwner(tb, "DROP TRIGGER fail_insert ON "+table)
}
