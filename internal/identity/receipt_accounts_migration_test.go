package identity_test

import (
	"io/fs"
	"log/slog"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
	"github.com/ndgkhoa/digital-wallet-api/internal/sample"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
	"github.com/ndgkhoa/digital-wallet-api/migrations"
)

// migrationsBefore holds the migrations older than the named one.
func migrationsBefore(tb testing.TB, name string) fstest.MapFS {
	tb.Helper()
	files, err := fs.Glob(migrations.FS, "*.sql")
	require.NoError(tb, err)
	older := fstest.MapFS{}
	for _, file := range files {
		if strings.Compare(file, name) >= 0 {
			continue
		}
		data, err := fs.ReadFile(migrations.FS, file)
		require.NoError(tb, err)
		older[file] = &fstest.MapFile{Data: data}
	}
	return older
}

func TestMigration_GivesExistingMerchantsReceiptAccounts(t *testing.T) {
	t.Parallel()
	database := testkit.EmptyPostgres(t)
	logger := slog.New(slog.DiscardHandler)
	require.NoError(t, postgres.Migrate(t.Context(), database.OwnerURL, migrationsBefore(t, "00018_split_merchant_receipts.sql"), logger))
	conn, err := pgx.Connect(t.Context(), database.OwnerURL)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close(t.Context()) })
	insertUser := `WITH account AS (INSERT INTO ledger_accounts (type, currency) VALUES ('liability', 'VND') RETURNING id),
		owner AS (INSERT INTO users (phone_number, full_name, password_hash, role, privacy_policy_version, consented_at)
			VALUES ($1, $3, 'x', $2, $4, now()) RETURNING id)
		INSERT INTO wallets (user_id, account_id, currency) SELECT owner.id, account.id, 'VND' FROM owner, account RETURNING id`
	var merchant, customer string
	require.NoError(t, conn.QueryRow(t.Context(), insertUser, "+84902000001", "merchant", sample.Get().TestData.MerchantName, sample.Get().PrivacyPolicyVersion).Scan(&merchant))
	require.NoError(t, conn.QueryRow(t.Context(), insertUser, "+84902000002", "customer", sample.Get().TestData.CustomerName, sample.Get().PrivacyPolicyVersion).Scan(&customer))

	require.NoError(t, postgres.Migrate(t.Context(), database.OwnerURL, migrations.FS, logger))

	var shards, liabilities, empty int
	require.NoError(t, conn.QueryRow(t.Context(), `SELECT count(DISTINCT r.shard), count(*) FILTER (WHERE a.type = 'liability'),
		count(*) FILTER (WHERE a.debits = 0 AND a.credits = 0)
		FROM wallet_receipt_accounts r JOIN ledger_accounts a ON a.id = r.account_id WHERE r.wallet_id = $1`, merchant).
		Scan(&shards, &liabilities, &empty))
	var customerReceipts int
	require.NoError(t, conn.QueryRow(t.Context(), "SELECT count(*) FROM wallet_receipt_accounts WHERE wallet_id = $1", customer).Scan(&customerReceipts))
	require.Equal(t, 16, shards)
	require.Equal(t, 16, liabilities)
	require.Equal(t, 16, empty)
	require.Zero(t, customerReceipts)
}
