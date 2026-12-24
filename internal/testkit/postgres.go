// Package testkit holds helpers shared by tests.
package testkit

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
	"github.com/ndgkhoa/digital-wallet-api/migrations"
)

const (
	postgresImage    = "postgres:18-alpine"
	emptyTemplate    = "wallet_empty"
	migratedTemplate = "wallet_migrated"
	ownerRole        = "wallet_owner"
	appRole          = "wallet_app"
)

var rolePassword = ids.New().String()

var cluster struct {
	once     sync.Once
	adminURL *url.URL
	err      error
}

type Database struct {
	Name     string
	OwnerURL string
	AppURL   string
}

func (d Database) Connect(tb testing.TB) *postgres.DB {
	tb.Helper()
	db, err := postgres.Connect(tb.Context(), postgres.Config{
		URL:            d.AppURL,
		MaxConns:       4,
		ConnectTimeout: 5 * time.Second,
		// Tests queue many writers on one row; on a loaded machine that passes 2 s.
		StatementTimeout:       15 * time.Second,
		LockTimeout:            10 * time.Second,
		IdleInTxSessionTimeout: 10 * time.Second,
	})
	require.NoError(tb, err)
	tb.Cleanup(db.Close)
	return db
}

// AsOwner runs sql as the schema owner, for what the application role may not do.
func (d Database) AsOwner(tb testing.TB, sql string, args ...any) {
	tb.Helper()
	conn, err := pgx.Connect(tb.Context(), d.OwnerURL)
	require.NoError(tb, err)
	defer func() { _ = conn.Close(tb.Context()) }()
	_, err = conn.Exec(tb.Context(), sql, args...)
	require.NoError(tb, err)
}

// FailOn makes every kind of statement on table fail, as a broken disk would.
func (d Database) FailOn(tb testing.TB, kind, table string) {
	tb.Helper()
	d.AsOwner(tb, `CREATE OR REPLACE FUNCTION fail_statement() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected failure'; END $$`)
	d.AsOwner(tb, "CREATE TRIGGER fail_statement BEFORE "+kind+" ON "+table+" FOR EACH ROW EXECUTE FUNCTION fail_statement()")
}

// Heal undoes FailOn.
func (d Database) Heal(tb testing.TB, table string) {
	tb.Helper()
	d.AsOwner(tb, "DROP TRIGGER fail_statement ON "+table)
}

func Postgres(tb testing.TB) Database {
	tb.Helper()
	return cloneDatabase(tb, migratedTemplate)
}

// EmptyPostgres returns a database with roles and grants but no migrations.
func EmptyPostgres(tb testing.TB) Database {
	tb.Helper()
	return cloneDatabase(tb, emptyTemplate)
}

func cloneDatabase(tb testing.TB, template string) Database {
	tb.Helper()
	if testing.Short() {
		tb.Skip("needs a Postgres container; skipped with -short")
	}
	cluster.once.Do(func() { cluster.adminURL, cluster.err = startCluster() })
	require.NoError(tb, cluster.err)

	name := "test_" + strings.ReplaceAll(ids.New().String(), "-", "")
	exec(tb, cluster.adminURL, fmt.Sprintf("CREATE DATABASE %s TEMPLATE %s OWNER %s", name, template, ownerRole))
	tb.Cleanup(func() {
		exec(tb, cluster.adminURL, fmt.Sprintf("DROP DATABASE %s WITH (FORCE)", name))
	})
	return Database{
		Name:     name,
		OwnerURL: roleURL(cluster.adminURL, ownerRole, name),
		AppURL:   roleURL(cluster.adminURL, appRole, name),
	}
}

func startCluster() (*url.URL, error) {
	ctx := context.Background()
	container, err := tcpostgres.Run(ctx, postgresImage,
		tcpostgres.WithDatabase(emptyTemplate),
		tcpostgres.WithInitScripts(initScript()),
		testcontainers.WithEnv(map[string]string{
			"WALLET_OWNER_PASSWORD":    rolePassword,
			"WALLET_APP_PASSWORD":      rolePassword,
			"WALLET_READONLY_PASSWORD": rolePassword,
		}),
		tcpostgres.BasicWaitStrategies(),
	)
	if err != nil {
		return nil, fmt.Errorf("start postgres container: %w", err)
	}
	connString, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		return nil, fmt.Errorf("read connection string: %w", err)
	}
	adminURL, err := url.Parse(connString)
	if err != nil {
		return nil, fmt.Errorf("parse connection string: %w", err)
	}
	adminURL.Path = "/postgres"

	if err := execContext(ctx, adminURL, fmt.Sprintf("CREATE DATABASE %s TEMPLATE %s OWNER %s", migratedTemplate, emptyTemplate, ownerRole)); err != nil {
		return nil, err
	}
	logger := slog.New(slog.DiscardHandler)
	if err := postgres.Migrate(ctx, roleURL(adminURL, ownerRole, migratedTemplate), migrations.FS, logger); err != nil {
		return nil, fmt.Errorf("migrate template: %w", err)
	}
	return adminURL, nil
}

func initScript() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "deploy", "postgres", "initdb", "01-create-roles.sh")
}

func roleURL(admin *url.URL, role, database string) string {
	u := *admin
	u.User = url.UserPassword(role, rolePassword)
	u.Path = "/" + database
	return u.String()
}

func exec(tb testing.TB, admin *url.URL, sql string) {
	tb.Helper()
	// Without cancel: a cleanup drops the database after the test context ends.
	require.NoError(tb, execContext(context.WithoutCancel(tb.Context()), admin, sql))
}

func execContext(ctx context.Context, admin *url.URL, sql string) error {
	conn, err := pgx.Connect(ctx, admin.String())
	if err != nil {
		return fmt.Errorf("connect as admin: %w", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, sql); err != nil {
		return fmt.Errorf("%s: %w", sql, err)
	}
	return nil
}
