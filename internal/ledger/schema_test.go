package ledger_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
)

const (
	insufficientPrivilege = "42501"
	restrictViolation     = "23001"
	checkViolation        = "23514"
)

func requireSQLState(tb testing.TB, err error, code string) {
	tb.Helper()
	var pgErr *pgconn.PgError
	require.ErrorAs(tb, err, &pgErr)
	require.Equal(tb, code, pgErr.Code, pgErr.Message)
}

func connectAs(tb testing.TB, url string) *pgx.Conn {
	tb.Helper()
	conn, err := pgx.Connect(tb.Context(), url)
	require.NoError(tb, err)
	tb.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

func TestSchema_PostedEntriesCannotChange(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	entry := f.mustPost(t, "transfer", ledger.Debit(f.wallet(t, 100), vnd(t, 50)), ledger.Credit(f.wallet(t, 0), vnd(t, 50)))
	app := connectAs(t, f.database.AppURL)
	owner := connectAs(t, f.database.OwnerURL)
	tests := []struct {
		name string
		conn *pgx.Conn
		sql  string
		code string
	}{
		{name: "app updates a posting", conn: app, sql: "UPDATE postings SET amount = amount * 2 WHERE entry_id = $1", code: insufficientPrivilege},
		{name: "app deletes a posting", conn: app, sql: "DELETE FROM postings WHERE entry_id = $1", code: insufficientPrivilege},
		{name: "app deletes an entry", conn: app, sql: "DELETE FROM journal_entries WHERE id = $1", code: insufficientPrivilege},
		{name: "app changes an account type", conn: app, sql: "UPDATE ledger_accounts SET allow_negative = true WHERE $1::uuid IS NOT NULL", code: insufficientPrivilege},
		{name: "owner updates a posting", conn: owner, sql: "UPDATE postings SET amount = amount * 2 WHERE entry_id = $1", code: restrictViolation},
		{name: "owner deletes an entry", conn: owner, sql: "DELETE FROM journal_entries WHERE id = $1", code: restrictViolation},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.conn.Exec(t.Context(), tt.sql, entry.ID())

			requireSQLState(t, err, tt.code)
		})
	}
	t.Run("owner truncates the journal", func(t *testing.T) {
		_, err := owner.Exec(t.Context(), "TRUNCATE postings, journal_entries CASCADE")

		requireSQLState(t, err, restrictViolation)
	})
	f.requireConsistent(t)
}

func TestSchema_UnbalancedEntryFailsAtCommit(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	from, to := f.wallet(t, 100), f.wallet(t, 0)
	app := connectAs(t, f.database.AppURL)
	tx, err := app.Begin(t.Context())
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(context.Background()) }()
	entryID := ids.New()
	_, err = tx.Exec(t.Context(), "INSERT INTO journal_entries (id, kind, reference) VALUES ($1, 'transfer', 'raw')", entryID)
	require.NoError(t, err)
	_, err = tx.Exec(t.Context(), `INSERT INTO postings (entry_id, account_id, amount, currency, balance_after, account_version)
		VALUES ($1, $2, 100, 'VND', 0, 9), ($1, $3, -99, 'VND', 99, 9)`, entryID, from, to)
	require.NoError(t, err, "the check is deferred to commit")

	err = tx.Commit(t.Context())

	requireSQLState(t, err, checkViolation)
}

func TestSchema_WalletCannotGoNegative(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wallet := f.wallet(t, 100)
	app := connectAs(t, f.database.AppURL)

	_, err := app.Exec(t.Context(), "UPDATE ledger_accounts SET debits = credits + 1 WHERE id = $1", wallet)

	requireSQLState(t, err, checkViolation)
}

func TestSchema_PostingsRecordBalanceAfter(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wallet := f.wallet(t, 100)
	f.mustPost(t, "transfer", ledger.Debit(wallet, vnd(t, 30)), ledger.Credit(f.wallet(t, 0), vnd(t, 30)))
	app := connectAs(t, f.database.AppURL)

	rows, err := app.Query(t.Context(),
		"SELECT balance_after, account_version FROM postings WHERE account_id = $1 ORDER BY account_version", wallet)
	require.NoError(t, err)
	got, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct{ Balance, Version int64 }])

	require.NoError(t, err)
	require.Equal(t, []struct{ Balance, Version int64 }{{Balance: 100, Version: 1}, {Balance: 70, Version: 2}}, got)
}

func TestService_Verify_FindsTamperedBalance(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wallet := f.wallet(t, 100)
	app := connectAs(t, f.database.AppURL)
	_, err := app.Exec(t.Context(), "UPDATE ledger_accounts SET credits = credits + 1 WHERE id = $1", wallet)
	require.NoError(t, err)

	report, err := f.ledger.Verify(t.Context())

	require.NoError(t, err)
	require.Equal(t, []uuid.UUID{wallet}, report.MismatchedAccounts)
	require.Empty(t, report.UnbalancedEntries)
}
