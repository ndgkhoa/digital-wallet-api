package app

import (
	"bytes"
	"context"
	"io"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/sample"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

func TestSeed_CreatesEachUserOnce(t *testing.T) {
	database := testkit.Postgres(t)
	t.Setenv("WALLET_ENV", "test")
	t.Setenv("WALLET_DB_URL", database.AppURL)
	t.Setenv("WALLET_REDIS_URL", "redis://127.0.0.1:1/0")
	t.Setenv("WALLET_BANK_URL", "http://127.0.0.1:1")
	t.Setenv("WALLET_BANK_CALLBACK_SECRET", "bank-callback-secret-0123456789ab")
	t.Setenv("WALLET_BANK_ACCOUNT_KEYS", "a1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	t.Setenv("WALLET_BANK_ACCOUNT_ACTIVE_KEY_ID", "a1")
	t.Setenv("WALLET_BANK_ACCOUNT_LOOKUP_KEY", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	t.Setenv("WALLET_WEBHOOK_SECRET_KEYS", "w1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	t.Setenv("WALLET_WEBHOOK_SECRET_ACTIVE_KEY_ID", "w1")
	t.Setenv("WALLET_AUTH_SIGNING_KEYS", "k1:"+testSeed)
	t.Setenv("WALLET_AUTH_ACTIVE_KEY_ID", "k1")
	t.Setenv("WALLET_AUTH_PIN_KEYS", "p1:"+testSeed)
	t.Setenv("WALLET_AUTH_PIN_ACTIVE_KEY_ID", "p1")
	cfg, err := LoadConfig()
	require.NoError(t, err)
	var logs bytes.Buffer

	require.NoError(t, Seed(t.Context(), cfg, Info{Stdout: &logs}, SeedOptions{}))
	require.NoError(t, Seed(t.Context(), cfg, Info{Stdout: &logs}, SeedOptions{}))
	require.NoError(t, Seed(t.Context(), cfg, Info{Stdout: &logs}, SeedOptions{Customers: 3}))

	var roles []string
	rows, err := database.Connect(t).Pool().Query(t.Context(), "SELECT role FROM users ORDER BY phone_number")
	require.NoError(t, err)
	for rows.Next() {
		var role string
		require.NoError(t, rows.Scan(&role))
		roles = append(roles, role)
	}
	require.NoError(t, rows.Err())
	require.Equal(t, []string{"customer", "customer", "customer", "support", "operator", "admin", "merchant", "customer", "customer", "customer"}, roles)
	require.Equal(t, 24, bytes.Count(logs.Bytes(), []byte("seeded user")))
	var balance, pins int64
	pool := database.Connect(t).Pool()
	require.NoError(t, pool.QueryRow(t.Context(), `
		SELECT a.credits - a.debits FROM ledger_accounts a
		JOIN wallets w ON w.account_id = a.id JOIN users u ON u.id = w.user_id
		WHERE u.phone_number = '+84900000001'`).Scan(&balance))
	require.Equal(t, int64(10_000_000), balance, "the deposit is made once")
	require.NoError(t, pool.QueryRow(t.Context(), "SELECT count(*) FROM transaction_pins").Scan(&pins))
	require.Equal(t, int64(10), pins)
	var merchants int64
	require.NoError(t, pool.QueryRow(t.Context(), "SELECT count(*) FROM merchants WHERE client_identity = $1", sample.Get().MerchantIdentity).Scan(&merchants))
	require.Equal(t, int64(1), merchants, "the merchant is bound to the dev certificate once")
	require.NotContains(t, logs.String(), "0900000001")
}

func TestSeed_RefusesOutsideLocalAndTest(t *testing.T) {
	t.Parallel()
	err := Seed(t.Context(), Config{Env: "production"}, Info{}, SeedOptions{})
	require.ErrorContains(t, err, "only in local and test")
	err = Seed(t.Context(), Config{Env: "test"}, Info{}, SeedOptions{Customers: 10_001})
	require.ErrorContains(t, err, "at most")
}

func TestSeed_ReportsAStepItCannotComplete(t *testing.T) {
	tests := []struct {
		name, revoke, wantErr string
	}{
		{name: "user", revoke: "INSERT ON users", wantErr: "seed customer 0900000001: register user"},
		{name: "PIN", revoke: "INSERT ON transaction_pins", wantErr: "save PIN"},
		{name: "deposit", revoke: "INSERT ON journal_entries", wantErr: "seed customer 0900000001"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { seedWithRevoked(t, tt.revoke, tt.wantErr) })
	}
}

func seedWithRevoked(tb testing.TB, revoke, want string) {
	tb.Helper()
	database := testkit.Postgres(tb)
	tb.Setenv("WALLET_ENV", "test")
	tb.Setenv("WALLET_DB_URL", database.AppURL)
	tb.Setenv("WALLET_REDIS_URL", "redis://127.0.0.1:1/0")
	tb.Setenv("WALLET_BANK_URL", "http://127.0.0.1:1")
	tb.Setenv("WALLET_BANK_CALLBACK_SECRET", "bank-callback-secret-0123456789ab")
	tb.Setenv("WALLET_BANK_ACCOUNT_KEYS", "a1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	tb.Setenv("WALLET_BANK_ACCOUNT_ACTIVE_KEY_ID", "a1")
	tb.Setenv("WALLET_BANK_ACCOUNT_LOOKUP_KEY", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	tb.Setenv("WALLET_WEBHOOK_SECRET_KEYS", "w1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	tb.Setenv("WALLET_WEBHOOK_SECRET_ACTIVE_KEY_ID", "w1")
	tb.Setenv("WALLET_AUTH_SIGNING_KEYS", "k1:"+testSeed)
	tb.Setenv("WALLET_AUTH_ACTIVE_KEY_ID", "k1")
	tb.Setenv("WALLET_AUTH_PIN_KEYS", "p1:"+testSeed)
	tb.Setenv("WALLET_AUTH_PIN_ACTIVE_KEY_ID", "p1")
	cfg, err := LoadConfig()
	require.NoError(tb, err)
	owner, err := pgx.Connect(tb.Context(), database.OwnerURL)
	require.NoError(tb, err)
	tb.Cleanup(func() { _ = owner.Close(context.WithoutCancel(tb.Context())) })
	_, err = owner.Exec(tb.Context(), "REVOKE "+revoke+" FROM wallet_app")
	require.NoError(tb, err)

	err = Seed(tb.Context(), cfg, Info{Stdout: io.Discard}, SeedOptions{})

	require.ErrorContains(tb, err, want)
}
