package app

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

func TestSeed_CreatesEachUserOnce(t *testing.T) {
	database := testkit.Postgres(t)
	t.Setenv("WALLET_ENV", "test")
	t.Setenv("WALLET_DB_URL", database.AppURL)
	t.Setenv("WALLET_REDIS_URL", "redis://127.0.0.1:1/0")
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
	require.Equal(t, []string{"customer", "customer", "customer", "support", "operator", "admin", "customer", "customer", "customer"}, roles)
	require.Equal(t, 21, bytes.Count(logs.Bytes(), []byte("seeded user")))
	var balance, pins int64
	pool := database.Connect(t).Pool()
	require.NoError(t, pool.QueryRow(t.Context(), `
		SELECT a.credits - a.debits FROM ledger_accounts a
		JOIN wallets w ON w.account_id = a.id JOIN users u ON u.id = w.user_id
		WHERE u.phone_number = '+84900000001'`).Scan(&balance))
	require.Equal(t, int64(10_000_000), balance, "the deposit is made once")
	require.NoError(t, pool.QueryRow(t.Context(), "SELECT count(*) FROM transaction_pins").Scan(&pins))
	require.Equal(t, int64(9), pins)
	require.NotContains(t, logs.String(), "0900000001")
}

func TestSeed_RefusesOutsideLocalAndTest(t *testing.T) {
	t.Parallel()
	err := Seed(t.Context(), Config{Env: "production"}, Info{}, SeedOptions{})
	require.ErrorContains(t, err, "only in local and test")
	err = Seed(t.Context(), Config{Env: "test"}, Info{}, SeedOptions{Customers: 10_001})
	require.ErrorContains(t, err, "at most")
}
