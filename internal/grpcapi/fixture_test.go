package grpcapi_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ndgkhoa/digital-wallet-api/internal/grpcapi"
	walletv1 "github.com/ndgkhoa/digital-wallet-api/internal/grpcapi/gen/wallet/v1"
	"github.com/ndgkhoa/digital-wallet-api/internal/hold"
	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/jobs"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/limits"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/certs"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry"
	"github.com/ndgkhoa/digital-wallet-api/internal/sample"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
	"github.com/ndgkhoa/digital-wallet-api/internal/webhook"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"
)

const (
	shopID = "spiffe://wallet/merchant/shop"
)

// password and pin are every test user's, from the shared sample data.
var (
	password = sample.Password()
	pin      = sample.PIN()
)

var (
	start       = time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC)
	lightArgon2 = identity.Argon2Params{MemoryKiB: 64, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32}
)

type fixture struct {
	ownerURL  string
	db        *postgres.DB
	ledger    *ledger.Service
	identity  *identity.Service
	holds     *hold.Service
	approvals *hold.Approvals
	ca        *certs.Authority
	addr      string
	logs      *testkit.SyncBuffer
	registry  *prometheus.Registry
	webhooks  *webhook.Service
	receiver  *receiver
}

// runningServer is one PaymentService and what a test reads from it.
type runningServer struct {
	ca       *certs.Authority
	addr     string
	logs     *testkit.SyncBuffer
	registry *prometheus.Registry
}

// newFixture serves PaymentService over TLS 1.3 on a local port, with a CA made for the test.
func newFixture(tb testing.TB) fixture {
	tb.Helper()
	database := testkit.Postgres(tb)
	db := database.Connect(tb)
	clk := testkit.NewClock(start)
	ledgerService, err := ledger.NewService(ledger.Deps{DB: db})
	require.NoError(tb, err)
	identityService := newIdentity(tb, db, ledgerService, clk)
	wallets, err := identity.NewWallets(db)
	require.NoError(tb, err)
	keys, err := idempotency.NewKeys(db, clk, 30*time.Second)
	require.NoError(tb, err)
	calendar, err := clock.NewCalendar("Asia/Ho_Chi_Minh")
	require.NoError(tb, err)
	checker, err := limits.NewChecker(limits.Limits{PerTransaction: 20_000_000, Daily: 50_000_000, Monthly: 100_000_000}, calendar)
	require.NoError(tb, err)
	receiver := newReceiver(tb)
	late := &jobs.LateEvents{}
	webhooks := testkit.Webhooks(tb, db, clk, late, webhook.SenderConfig{AllowPrivateNetworks: true, RootCAs: receiver.roots})
	riverClient, err := jobs.NewClient(db.Pool(), slog.New(slog.DiscardHandler), jobs.Config{}, jobs.Workers{Webhooks: webhooks})
	require.NoError(tb, err)
	late.Attach(riverClient)
	holds, err := hold.NewService(hold.Config{MaxAmount: 1_000_000_000_000, Limits: checker},
		hold.Deps{DB: db, Ledger: ledgerService, Wallets: wallets, Keys: keys, Events: webhooks, Clock: clk})
	require.NoError(tb, err)

	approvals, err := hold.NewApprovals(holds, identityService)
	require.NoError(tb, err)

	srv := startServer(tb, holds, webhooks, wallets)
	return fixture{
		ownerURL: database.OwnerURL, db: db, ledger: ledgerService, identity: identityService, holds: holds, approvals: approvals,
		webhooks: webhooks, receiver: receiver, ca: srv.ca, addr: srv.addr, logs: srv.logs, registry: srv.registry,
	}
}

// startServer serves PaymentService over TLS 1.3 on a local port, with a CA made for the test.
func startServer(tb testing.TB, holds *hold.Service, webhooks *webhook.Service, merchants grpcapi.MerchantFinder) runningServer {
	tb.Helper()
	// TLS checks validity against the real clock, so certificates use it too.
	now := clock.System{}.Now()
	ca, err := certs.NewAuthority("test CA", now, time.Hour)
	require.NoError(tb, err)
	server, err := ca.Server([]string{"localhost", "127.0.0.1"}, now, time.Hour)
	require.NoError(tb, err)
	dir := tb.TempDir()
	write := func(name string, data []byte) string {
		path := filepath.Join(dir, name)
		require.NoError(tb, os.WriteFile(path, data, 0o600))
		return path
	}
	serverTLS, err := grpcapi.ServerTLS(write("server.pem", server.Cert), write("server-key.pem", server.Key), write("ca.pem", ca.PEM))
	require.NoError(tb, err)
	logs := &testkit.SyncBuffer{}
	logger := telemetry.NewLogger(logs, telemetry.LoggerConfig{Level: slog.LevelDebug, Service: "test", Version: "test", Env: "test"})
	registry := prometheus.NewRegistry()
	srv, err := grpcapi.NewServer(grpcapi.Config{TLS: serverTLS, RequestTimeout: 5 * time.Second},
		grpcapi.Deps{Logger: logger, Registry: registry, Holds: holds, Webhooks: webhooks, Merchants: merchants})
	require.NoError(tb, err)
	listener, err := new(net.ListenConfig).Listen(tb.Context(), "tcp", "127.0.0.1:0")
	require.NoError(tb, err)
	go func() { _ = srv.Serve(listener) }()
	tb.Cleanup(srv.Stop)
	return runningServer{ca: ca, addr: listener.Addr().String(), logs: logs, registry: registry}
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

// client dials with a certificate naming id; an empty id dials with no client certificate.
func (f fixture) client(tb testing.TB, id string) walletv1.PaymentServiceClient {
	tb.Helper()
	return walletv1.NewPaymentServiceClient(f.conn(tb, id))
}

func (f fixture) conn(tb testing.TB, id string) *grpc.ClientConn {
	tb.Helper()
	roots := x509.NewCertPool()
	require.True(tb, roots.AppendCertsFromPEM(f.ca.PEM))
	cfg := &tls.Config{RootCAs: roots, ServerName: "localhost", MinVersion: tls.VersionTLS13}
	if id != "" {
		leaf, err := f.ca.Client(id, clock.System{}.Now(), time.Hour)
		require.NoError(tb, err)
		pair, err := tls.X509KeyPair(leaf.Cert, leaf.Key)
		require.NoError(tb, err)
		cfg.Certificates = []tls.Certificate{pair}
	}
	conn, err := grpc.NewClient(f.addr, grpc.WithTransportCredentials(credentials.NewTLS(cfg)))
	require.NoError(tb, err)
	tb.Cleanup(func() { _ = conn.Close() })
	return conn
}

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
	amount, err := money.New(balance, money.VND)
	require.NoError(tb, err)
	bank, err := f.ledger.SystemAccountID(tb.Context(), ledger.Shard(ledger.BankSettlement, wallet.AccountID), money.VND)
	require.NoError(tb, err)
	entry, err := ledger.NewEntry(ids.New(), "deposit", ids.New().String(), ledger.Debit(bank, amount), ledger.Credit(wallet.AccountID, amount))
	require.NoError(tb, err)
	require.NoError(tb, f.db.InTx(tb.Context(), func(tx pgx.Tx) error {
		_, err := f.ledger.Post(tb.Context(), tx, entry)
		return err
	}))
	return wallet
}

func (f fixture) merchant(tb testing.TB, phone, id string) identity.Wallet {
	tb.Helper()
	profile, err := f.identity.RegisterMerchant(tb.Context(), identity.RegisterCommand{
		PhoneNumber: phone, FullName: sample.Get().TestData.MerchantName, Password: password, PrivacyPolicyVersion: sample.Get().PrivacyPolicyVersion,
	}, id)
	require.NoError(tb, err)
	wallet, err := f.identity.WalletOf(tb.Context(), profile.UserID)
	require.NoError(tb, err)
	return wallet
}

func (f fixture) balance(tb testing.TB, w identity.Wallet) int64 {
	tb.Helper()
	account, err := f.ledger.Account(tb.Context(), w.AccountID)
	require.NoError(tb, err)
	balance, err := account.Balance()
	require.NoError(tb, err)
	return balance.Minor()
}

// asOwner runs SQL as the schema owner, for changes the app role may not make.
func (f fixture) asOwner(tb testing.TB, sql string) {
	tb.Helper()
	conn, err := pgx.Connect(tb.Context(), f.ownerURL)
	require.NoError(tb, err)
	defer func() { _ = conn.Close(context.Background()) }()
	_, err = conn.Exec(tb.Context(), sql)
	require.NoError(tb, err)
}

// approve is the customer agreeing in the wallet app, which the merchant never sees.
func (f fixture) approve(tb testing.TB, w identity.Wallet, paymentID string) {
	tb.Helper()
	_, err := f.approvals.Approve(tb.Context(), hold.ApproveCommand{
		UserID: w.UserID, IdempotencyKey: key(), PIN: pin, PaymentID: uuid.MustParse(paymentID),
	})
	require.NoError(tb, err)
}

func vnd(minor int64) *walletv1.Money {
	return &walletv1.Money{Minor: minor, Currency: "VND"}
}

func key() string {
	return ids.New().String()
}

// requireStatus checks the gRPC code and the code of docs/error-codes.md in the ErrorInfo detail.
func requireStatus(tb testing.TB, err error, code string, reason string) {
	tb.Helper()
	st, ok := status.FromError(err)
	require.True(tb, ok, "%v", err)
	require.Equal(tb, code, st.Code().String(), st.Message())
	var info *errdetails.ErrorInfo
	for _, d := range st.Details() {
		if i, ok := d.(*errdetails.ErrorInfo); ok {
			info = i
		}
	}
	require.NotNil(tb, info, "status carries an ErrorInfo")
	require.Equal(tb, reason, info.GetReason())
	require.Equal(tb, "digital-wallet-api", info.GetDomain())
}

// receiver is a merchant's HTTPS endpoint that keeps what it was sent.
type receiver struct {
	url      string
	roots    *x509.CertPool
	mu       sync.Mutex
	requests []received
	status   atomic.Int32
}

type received struct {
	header http.Header
	body   []byte
}

func newReceiver(tb testing.TB) *receiver {
	tb.Helper()
	r := &receiver{}
	r.status.Store(http.StatusNoContent)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.requests = append(r.requests, received{header: req.Header.Clone(), body: body})
		r.mu.Unlock()
		w.WriteHeader(int(r.status.Load()))
	}))
	tb.Cleanup(server.Close)
	r.url, r.roots = server.URL, x509.NewCertPool()
	r.roots.AddCert(server.Certificate())
	return r
}

func (r *receiver) received() []received {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.requests)
}
