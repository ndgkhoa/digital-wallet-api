package postgres_test

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
	"github.com/ndgkhoa/digital-wallet-api/migrations"
)

func TestDB_InTx(t *testing.T) {
	t.Parallel()
	db := testkit.Postgres(t).Connect(t)
	ctx := t.Context()

	t.Run("serialization failure runs the whole function again", func(t *testing.T) {
		t.Parallel()
		var attempts atomic.Int32

		err := db.InTx(ctx, func(tx pgx.Tx) error {
			if attempts.Add(1) == 1 {
				return raise(ctx, tx, "40001")
			}
			return nil
		})

		require.NoError(t, err)
		require.Equal(t, int32(2), attempts.Load())
	})

	t.Run("deadlock that keeps happening gives up after three attempts", func(t *testing.T) {
		t.Parallel()
		var attempts atomic.Int32

		err := db.InTx(ctx, func(tx pgx.Tx) error {
			attempts.Add(1)
			return raise(ctx, tx, "40P01")
		})

		var pgErr *pgconn.PgError
		require.ErrorAs(t, err, &pgErr)
		require.Equal(t, "40P01", pgErr.Code)
		require.Equal(t, int32(3), attempts.Load())
	})

	t.Run("other errors are returned at once", func(t *testing.T) {
		t.Parallel()
		errBusiness := errors.New("insufficient funds")
		var attempts atomic.Int32

		err := db.InTx(ctx, func(pgx.Tx) error {
			attempts.Add(1)
			return errBusiness
		})

		require.ErrorIs(t, err, errBusiness)
		require.Equal(t, int32(1), attempts.Load())
	})

	t.Run("an error rolls back the writes", func(t *testing.T) {
		t.Parallel()
		errStop := errors.New("stop")

		err := db.InTx(ctx, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "CREATE TEMP TABLE rollback_probe (id int)"); err != nil {
				return err
			}
			return errStop
		})

		require.ErrorIs(t, err, errStop)
		var exists bool
		require.NoError(t, db.Pool().QueryRow(ctx, "SELECT to_regclass('pg_temp.rollback_probe') IS NOT NULL").Scan(&exists))
		require.False(t, exists)
	})
}

func TestMigrate_ConcurrentInstancesApplyEachMigrationOnce(t *testing.T) {
	t.Parallel()
	database := testkit.EmptyPostgres(t)
	logger := slog.New(slog.DiscardHandler)
	const instances = 4

	var wg sync.WaitGroup
	errs := make([]error, instances)
	for i := range instances {
		wg.Go(func() {
			errs[i] = postgres.Migrate(t.Context(), database.OwnerURL, migrations.FS, logger)
		})
	}
	wg.Wait()

	for _, err := range errs {
		require.NoError(t, err)
	}
	var applied int
	db := database.Connect(t)
	require.NoError(t, db.Pool().QueryRow(t.Context(), "SELECT count(*) FROM goose_db_version WHERE version_id > 0").Scan(&applied))
	files, err := fs.Glob(migrations.FS, "*.sql")
	require.NoError(t, err)
	require.Len(t, files, applied)
}

func TestNewSchemaCheck_RejectsUnversionedMigration(t *testing.T) {
	t.Parallel()
	migrations := fstest.MapFS{"create_ledger.sql": {Data: []byte("SELECT 1;")}}

	_, err := postgres.NewSchemaCheck(nil, migrations)

	require.ErrorContains(t, err, "migration create_ledger.sql")
}

func TestSchemaCheck(t *testing.T) {
	t.Parallel()

	t.Run("passes when every migration is applied", func(t *testing.T) {
		t.Parallel()
		check := schemaCheck(t, testkit.Postgres(t))

		require.NoError(t, check.Check(t.Context()))
	})

	t.Run("fails while migrations are pending", func(t *testing.T) {
		t.Parallel()
		check := schemaCheck(t, testkit.EmptyPostgres(t))

		require.ErrorIs(t, check.Check(t.Context()), postgres.ErrMigrationsPending)
	})
}

func TestApplicationRole_CannotChangeSchema(t *testing.T) {
	t.Parallel()
	db := testkit.Postgres(t).Connect(t)

	_, err := db.Pool().Exec(t.Context(), "CREATE TABLE intruder (id int)")

	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	require.Equal(t, "42501", pgErr.Code)
}

func TestApplicationRole_OnlyReadsViews(t *testing.T) {
	t.Parallel()
	db := testkit.Postgres(t).Connect(t)

	var writable []string
	rows, err := db.Pool().Query(t.Context(), `
		SELECT relname FROM pg_class WHERE relnamespace = 'public'::regnamespace AND relkind = 'v'
		  AND (has_table_privilege('wallet_app', oid, 'INSERT') OR has_table_privilege('wallet_app', oid, 'UPDATE')
		    OR has_table_privilege('wallet_app', oid, 'DELETE'))`)
	require.NoError(t, err)
	for rows.Next() {
		var name string
		require.NoError(t, rows.Scan(&name))
		writable = append(writable, name)
	}
	require.NoError(t, rows.Err())

	require.Empty(t, writable, "views the application role may write to")
}

func TestDB_PoolCollectorReportsTheConfiguredPool(t *testing.T) {
	t.Parallel()
	db := testkit.Postgres(t).Connect(t)
	require.NoError(t, db.Ping(t.Context()))

	collector := db.PoolCollector()

	require.Equal(t, 6, testutil.CollectAndCount(collector))
	require.NoError(t, testutil.CollectAndCompare(collector, strings.NewReader(`
# HELP wallet_db_pool_max_connections Most connections the pool may open.
# TYPE wallet_db_pool_max_connections gauge
wallet_db_pool_max_connections 4
`), "wallet_db_pool_max_connections"))
}

func schemaCheck(tb testing.TB, database testkit.Database) *postgres.SchemaCheck {
	tb.Helper()
	check, err := postgres.NewSchemaCheck(database.Connect(tb), migrations.FS)
	require.NoError(tb, err)
	return check
}

func raise(ctx context.Context, tx pgx.Tx, sqlState string) error {
	_, err := tx.Exec(ctx, "DO $$ BEGIN RAISE EXCEPTION 'forced' USING ERRCODE = '"+sqlState+"'; END $$")
	return err
}
