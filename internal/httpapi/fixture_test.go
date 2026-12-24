package httpapi_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/prometheus/client_golang/prometheus"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/audit"
	"github.com/ndgkhoa/digital-wallet-api/internal/bank"
	"github.com/ndgkhoa/digital-wallet-api/internal/funding"
	"github.com/ndgkhoa/digital-wallet-api/internal/hold"
	"github.com/ndgkhoa/digital-wallet-api/internal/httpapi"
	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/jobs"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/limits"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/httpserver"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ratelimit"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry"
	"github.com/ndgkhoa/digital-wallet-api/internal/reconcile"
	"github.com/ndgkhoa/digital-wallet-api/internal/sample"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
	"github.com/ndgkhoa/digital-wallet-api/internal/transfer"
	"github.com/ndgkhoa/digital-wallet-api/internal/webhook"
)

const (
	testBankSecret = "bank-callback-secret-0123456789ab"
)

// testPolicy, testPassword and testPIN are every test user's, from the shared sample data.
var (
	testPolicy   = sample.Get().PrivacyPolicyVersion
	testPassword = sample.Password()
	testPIN      = sample.PIN()
)

type api struct {
	registry  *prometheus.Registry
	router    *gin.Engine
	tokens    *identity.AccessTokens
	ledger    *ledger.Service
	db        *postgres.DB
	logs      *testkit.SyncBuffer
	clock     *testkit.Clock
	identity  *identity.Service
	holds     *hold.Service
	reconcile *reconcile.Service
	ownerURL  string
}

func newAPI(tb testing.TB) api {
	tb.Helper()
	return newAPIWithRedis(tb, testkit.Redis(tb))
}

func newAPIWithRedis(tb testing.TB, rdb *goredis.Client) api {
	tb.Helper()
	database := testkit.Postgres(tb)
	db := database.Connect(tb)
	clk := testkit.NewClock(time.Date(2026, 12, 19, 8, 0, 0, 0, time.UTC))
	registry := prometheus.NewRegistry()
	logs := &testkit.SyncBuffer{}
	logger := telemetry.NewLogger(logs, telemetry.LoggerConfig{Level: slog.LevelDebug, Service: "test", Version: "test", Env: "test"})

	tokens := newTokensForTest(tb, clk)
	ledgerService, err := ledger.NewService(ledger.Deps{DB: db})
	require.NoError(tb, err)
	hasher, err := identity.NewPasswordHasher(identity.Argon2Params{MemoryKiB: 64, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32}, 4)
	require.NoError(tb, err)
	service, err := identity.NewService(tb.Context(),
		identity.Config{PrivacyPolicyVersion: testPolicy, SessionTTL: 24 * time.Hour},
		identity.Deps{DB: db, Ledger: ledgerService, Hasher: hasher, PINHasher: testPINHasher(tb), AccessTokens: tokens, Audit: testkit.AuditLog(tb, db, clk), Clock: clk},
	)
	require.NoError(tb, err)
	transfers := newTransfersForTest(tb, db, ledgerService, service, clk)
	limiter, err := ratelimit.New(rdb, registry, ids.New().String()+":")
	require.NoError(tb, err)
	deposits, withdrawals, inbox := newFundingForTest(tb, db, ledgerService, service, clk)
	holds, payments := newPaymentsForTest(tb, db, ledgerService, service, clk)
	reconciliation := newReconcileForTest(tb, db, ledgerService, clk)

	router, err := httpapi.NewRouter(
		httpapi.RouterConfig{RequestTimeout: 5 * time.Second, BodyLimit: 64 << 10, BankCallbackSecret: []byte(testBankSecret)},
		httpapi.RouterDeps{
			Logger: logger, Metrics: httpserver.NewMetrics(registry), Registry: registry,
			Identity: service, Ledger: ledgerService, Transfers: transfers, AccessTokens: tokens, Limiter: limiter,
			Deposits: deposits, Withdrawals: withdrawals, Payments: payments, Reconcile: reconciliation, Inbox: inbox, Clock: clk,
		},
	)
	require.NoError(tb, err)
	return api{
		registry: registry,
		router:   router, tokens: tokens, ledger: ledgerService, db: db, logs: logs, clock: clk,
		identity: service, holds: holds, reconcile: reconciliation, ownerURL: database.OwnerURL,
	}
}

func newTokensForTest(tb testing.TB, clk *testkit.Clock) *identity.AccessTokens {
	tb.Helper()
	_, key, err := ed25519.GenerateKey(nil)
	require.NoError(tb, err)
	tokens, err := identity.NewAccessTokens(identity.TokenConfig{
		Issuer: "wallet", Audience: "wallet", TTL: 15 * time.Minute, Keys: map[string]ed25519.PrivateKey{"k1": key}, ActiveKeyID: "k1",
	}, clk)
	require.NoError(tb, err)
	return tokens
}

type call struct {
	method   string
	path     string
	body     any
	rawBody  []byte
	token    string
	clientIP string
	headers  map[string]string
}

func (a api) do(tb testing.TB, c call) *httptest.ResponseRecorder {
	tb.Helper()
	var body io.Reader
	if c.body != nil {
		raw, err := json.Marshal(c.body)
		require.NoError(tb, err)
		body = bytes.NewReader(raw)
	}
	if c.rawBody != nil {
		body = bytes.NewReader(c.rawBody)
	}
	request := httptest.NewRequestWithContext(tb.Context(), c.method, c.path, body)
	if c.body != nil || c.rawBody != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		request.Header.Set("Authorization", "Bearer "+c.token)
	}
	for name, value := range c.headers {
		request.Header.Set(name, value)
	}
	request.RemoteAddr = "192.0.2.10:4000"
	if c.clientIP != "" {
		request.RemoteAddr = c.clientIP + ":4000"
	}
	response := httptest.NewRecorder()
	a.router.ServeHTTP(response, request)
	return response
}

func decode[T any](tb testing.TB, response *httptest.ResponseRecorder) T {
	tb.Helper()
	var v T
	require.NoError(tb, json.Unmarshal(response.Body.Bytes(), &v), response.Body.String())
	return v
}

func (a api) register(tb testing.TB, phone string) {
	tb.Helper()
	response := a.do(tb, call{method: http.MethodPost, path: "/v1/users", body: map[string]string{
		"phone_number": phone, "full_name": sample.Get().TestData.CustomerName, "password": testPassword, "privacy_policy_version": testPolicy,
	}})
	require.Equal(tb, http.StatusCreated, response.Code, response.Body.String())
}

func (a api) login(tb testing.TB, phone string) map[string]any {
	tb.Helper()
	response := a.do(tb, call{method: http.MethodPost, path: "/v1/sessions", body: map[string]string{"phone_number": phone, "password": testPassword}})
	require.Equal(tb, http.StatusCreated, response.Code, response.Body.String())
	return decode[map[string]any](tb, response)
}

func requireProblem(tb testing.TB, response *httptest.ResponseRecorder, status int, code string) {
	tb.Helper()
	require.Equal(tb, status, response.Code, response.Body.String())
	require.True(tb, strings.HasPrefix(response.Header().Get("Content-Type"), httpserver.ProblemContentType))
	require.Equal(tb, code, decode[httpserver.Problem](tb, response).Code)
}

func testPINHasher(tb testing.TB) *identity.PINHasher {
	tb.Helper()
	hasher, err := identity.NewPINHasher(map[string][]byte{"p1": bytes.Repeat([]byte{1}, 32)}, "p1", identity.Argon2Params{MemoryKiB: 64, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32})
	require.NoError(tb, err)
	return hasher
}

// newFundingForTest points the bank nowhere: handlers never call it.
func newFundingForTest(tb testing.TB, db *postgres.DB, ledgerService *ledger.Service, identityService *identity.Service, clk *testkit.Clock) (*funding.Deposits, *funding.Withdrawals, *funding.Inbox) {
	tb.Helper()
	client, err := bank.NewClient(bank.Defaults("http://127.0.0.1:1"), prometheus.NewRegistry(), slog.New(slog.DiscardHandler))
	require.NoError(tb, err)
	wallets, err := identity.NewWallets(db)
	require.NoError(tb, err)
	deposits, err := funding.NewDeposits(funding.DepositsDeps{DB: db, Ledger: ledgerService, Wallets: wallets, Bank: client, Clock: clk})
	require.NoError(tb, err)
	accounts, err := funding.NewAccountCipher(map[string][]byte{"a1": bytes.Repeat([]byte{2}, 32)}, "a1", bytes.Repeat([]byte{3}, 32))
	require.NoError(tb, err)
	payouts, err := funding.NewPayouts(funding.PayoutsDeps{DB: db, Ledger: ledgerService, Bank: client, Accounts: accounts, Clock: clk})
	require.NoError(tb, err)
	riverClient, err := jobs.NewClient(db.Pool(), slog.New(slog.DiscardHandler), jobs.Config{}, jobs.Workers{Deposits: deposits, Payouts: payouts})
	require.NoError(tb, err)
	events := jobs.NewEvents(riverClient)
	inbox, err := funding.NewInbox(funding.InboxDeps{DB: db, Events: events, Clock: clk})
	require.NoError(tb, err)
	keys, err := idempotency.NewKeys(db, clk, 30*time.Second)
	require.NoError(tb, err)
	withdrawals, err := funding.NewWithdrawals(
		funding.WithdrawalsConfig{MaxAmount: 1_000_000_000_000, Limits: testLimits(tb)},
		funding.WithdrawalsDeps{DB: db, Ledger: ledgerService, Identity: identityService, Keys: keys, Events: events, Accounts: accounts, Clock: clk},
	)
	require.NoError(tb, err)
	return deposits, withdrawals, inbox
}

// newReconcileForTest never reaches the bank: tests import their files directly.
func newReconcileForTest(tb testing.TB, db *postgres.DB, ledgerService *ledger.Service, clk *testkit.Clock) *reconcile.Service {
	tb.Helper()
	client, err := bank.NewClient(bank.Defaults("http://127.0.0.1:1"), prometheus.NewRegistry(), slog.New(slog.DiscardHandler))
	require.NoError(tb, err)
	keys, err := idempotency.NewKeys(db, clk, 30*time.Second)
	require.NoError(tb, err)
	auditLog, err := audit.NewLog(db, clk)
	require.NoError(tb, err)
	calendar, err := clock.NewCalendar("Asia/Ho_Chi_Minh")
	require.NoError(tb, err)
	service, err := reconcile.NewService(reconcile.Deps{
		DB: db, Ledger: ledgerService, Bank: client, Audit: auditLog, Keys: keys, Calendar: calendar, Clock: clk,
	})
	require.NoError(tb, err)
	return service
}

func newPaymentsForTest(tb testing.TB, db *postgres.DB, ledgerService *ledger.Service, identityService *identity.Service, clk *testkit.Clock) (*hold.Service, *hold.Approvals) {
	tb.Helper()
	wallets, err := identity.NewWallets(db)
	require.NoError(tb, err)
	keys, err := idempotency.NewKeys(db, clk, 30*time.Second)
	require.NoError(tb, err)
	holds, err := hold.NewService(hold.Config{MaxAmount: 1_000_000_000_000, Limits: testLimits(tb)},
		hold.Deps{
			DB: db, Ledger: ledgerService, Wallets: wallets, Keys: keys, Clock: clk,
			Events: testkit.Webhooks(tb, db, clk, testkit.NoWebhookJobs{}, webhook.SenderConfig{}),
		})
	require.NoError(tb, err)
	payments, err := hold.NewApprovals(holds, identityService)
	require.NoError(tb, err)
	return holds, payments
}

func newTransfersForTest(tb testing.TB, db *postgres.DB, ledgerService *ledger.Service, identityService *identity.Service, clk *testkit.Clock) *transfer.Service {
	tb.Helper()
	keys, err := idempotency.NewKeys(db, clk, 30*time.Second)
	require.NoError(tb, err)
	riverClient, err := jobs.NewClient(db.Pool(), slog.New(slog.DiscardHandler), jobs.Config{}, jobs.Workers{})
	require.NoError(tb, err)
	transfers, err := transfer.NewService(
		transfer.Config{
			Fees:      transfer.PercentageFee{BasisPoints: 50, Min: 1_000, Max: 10_000},
			Limits:    testLimits(tb),
			MaxAmount: 1_000_000_000_000,
		},
		transfer.Deps{DB: db, Ledger: ledgerService, Identity: identityService, Keys: keys, Events: jobs.NewEvents(riverClient), Clock: clk},
	)
	require.NoError(tb, err)
	return transfers
}

type customer struct {
	token     string
	walletID  string
	accountID uuid.UUID
}

// customer registers, logs in, sets the PIN and deposits balance.
func (a api) customer(tb testing.TB, phone string, balance int64) customer {
	tb.Helper()
	a.register(tb, phone)
	token := a.login(tb, phone)["access_token"].(string)
	response := a.do(tb, call{method: http.MethodPut, path: "/v1/me/pin", token: token, body: map[string]string{"password": testPassword, "pin": testPIN}})
	require.Equal(tb, http.StatusNoContent, response.Code, response.Body.String())
	me := decode[map[string]any](tb, a.do(tb, call{method: http.MethodGet, path: "/v1/me", token: token}))
	walletID := me["wallet_id"].(string)
	var accountID uuid.UUID
	require.NoError(tb, a.db.Pool().QueryRow(tb.Context(), "SELECT account_id FROM wallets WHERE id = $1", walletID).Scan(&accountID))
	if balance > 0 {
		bank, err := a.ledger.SystemAccount(tb.Context(), ledger.Shard(ledger.BankSettlement, accountID), money.VND)
		require.NoError(tb, err)
		amount, err := money.New(balance, money.VND)
		require.NoError(tb, err)
		entry, err := ledger.NewEntry(ids.New(), "deposit", ids.New().String(), ledger.Debit(bank.ID(), amount), ledger.Credit(accountID, amount))
		require.NoError(tb, err)
		require.NoError(tb, a.db.InTx(tb.Context(), func(tx pgx.Tx) error {
			_, err := a.ledger.Post(tb.Context(), tx, entry)
			return err
		}))
	}
	return customer{token: token, walletID: walletID, accountID: accountID}
}

func transferCall(from customer, toPhone, amount, key string) call {
	return call{
		method: http.MethodPost, path: "/v1/transfers", token: from.token,
		headers: map[string]string{"Idempotency-Key": key, "Transaction-PIN": testPIN},
		body:    map[string]any{"recipient": map[string]string{"phone_number": toPhone}, "amount": amount, "currency": "VND", "note": sample.Get().TestData.TransferNote},
	}
}

// failInserts makes every insert into table fail, as a broken disk or a full table would.
func (a api) failInserts(tb testing.TB, table string) {
	tb.Helper()
	conn, err := pgx.Connect(tb.Context(), a.ownerURL)
	require.NoError(tb, err)
	defer func() { _ = conn.Close(context.Background()) }()
	for _, sql := range []string{
		`CREATE OR REPLACE FUNCTION fail_insert() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected failure'; END $$`,
		"CREATE TRIGGER fail_insert BEFORE INSERT ON " + table + " FOR EACH ROW EXECUTE FUNCTION fail_insert()",
	} {
		_, err := conn.Exec(tb.Context(), sql)
		require.NoError(tb, err)
	}
}

func testLimits(tb testing.TB) *limits.Checker {
	tb.Helper()
	calendar, err := clock.NewCalendar("Asia/Ho_Chi_Minh")
	require.NoError(tb, err)
	checker, err := limits.NewChecker(limits.Limits{PerTransaction: 20_000_000, Daily: 50_000_000, Monthly: 100_000_000}, calendar)
	require.NoError(tb, err)
	return checker
}
