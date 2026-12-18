package postgres

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry/logkey"
)

const undefinedTable = "42P01"

var ErrMigrationsPending = errors.New("database schema is behind the application")

// Migrate holds a session lock, so instances starting together apply each migration once.
func Migrate(ctx context.Context, url string, migrations fs.FS, logger *slog.Logger) error {
	connConfig, err := pgx.ParseConfig(url)
	if err != nil {
		// The parse error can quote the password.
		return errors.New("parse migration database URL: invalid format")
	}
	db := stdlib.OpenDB(*connConfig)
	defer func() { _ = db.Close() }()

	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return fmt.Errorf("create migration lock: %w", err)
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations, goose.WithSessionLocker(locker))
	if err != nil {
		return fmt.Errorf("load migrations: %w", err)
	}
	results, err := provider.Up(ctx)
	if err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}
	for _, result := range results {
		logger.InfoContext(ctx, "migration applied", slog.Int64(logkey.MigrationVersion, result.Source.Version))
	}
	return nil
}

// SchemaCheck reads goose's table directly: goose's own version calls try to create it, which the app role may not do.
type SchemaCheck struct {
	db     *DB
	latest int64
}

func NewSchemaCheck(db *DB, migrations fs.FS) (*SchemaCheck, error) {
	names, err := fs.Glob(migrations, "*.sql")
	if err != nil {
		return nil, fmt.Errorf("list migrations: %w", err)
	}
	var latest int64
	for _, name := range names {
		version, err := goose.NumericComponent(name)
		if err != nil {
			return nil, fmt.Errorf("migration %s: %w", name, err)
		}
		latest = max(latest, version)
	}
	return &SchemaCheck{db: db, latest: latest}, nil
}

func (c *SchemaCheck) Check(ctx context.Context) error {
	var current int64
	err := c.db.pool.QueryRow(ctx, `SELECT coalesce(max(version_id), 0) FROM goose_db_version WHERE is_applied`).Scan(&current)
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == undefinedTable {
		return ErrMigrationsPending
	}
	if err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	if current < c.latest {
		return ErrMigrationsPending
	}
	return nil
}
