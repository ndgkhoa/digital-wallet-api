package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry/logkey"
)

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

type SchemaCheck struct {
	provider *goose.Provider
	db       *sql.DB
}

func NewSchemaCheck(db *DB, migrations fs.FS) (*SchemaCheck, error) {
	sqlDB := stdlib.OpenDBFromPool(db.pool)
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations)
	if err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("load migrations: %w", err)
	}
	return &SchemaCheck{provider: provider, db: sqlDB}, nil
}

func (c *SchemaCheck) Check(ctx context.Context) error {
	current, err := c.provider.GetDBVersion(ctx)
	if err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	sources := c.provider.ListSources()
	if len(sources) > 0 && current < sources[len(sources)-1].Version {
		return ErrMigrationsPending
	}
	return nil
}

func (c *SchemaCheck) Close() error {
	return c.db.Close()
}
