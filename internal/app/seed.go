package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry/logkey"
)

// SeedPassword is the password of every seeded user; seeding refuses to run outside local and test.
const SeedPassword = "seed-password-1"

var seedUsers = []struct {
	phone string
	name  string
	role  identity.Role
}{
	{"0900000001", "Khách hàng Một", identity.RoleCustomer},
	{"0900000002", "Khách hàng Hai", identity.RoleCustomer},
	{"0900000003", "Cửa hàng Mẫu", identity.RoleCustomer},
	{"0900000004", "Nhân viên Hỗ trợ", identity.RoleSupport},
	{"0900000005", "Nhân viên Vận hành", identity.RoleOperator},
	{"0900000006", "Quản trị viên", identity.RoleAdmin},
}

// Seed creates sample users once; running it again changes nothing.
func Seed(ctx context.Context, cfg Config, info Info) (err error) {
	if cfg.Env != "local" && cfg.Env != "test" {
		return fmt.Errorf("seed runs only in local and test, not %s", cfg.Env)
	}
	if err := cfg.requireServeSettings(); err != nil {
		return err
	}
	logger, _ := newLogger(cfg, info)
	db, err := connect(ctx, cfg)
	if err != nil {
		return err
	}
	defer db.Close()
	d, err := newDomain(ctx, cfg, db, telemetry.NewRegistry())
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, d.close()) }()
	for _, u := range seedUsers {
		_, err := d.identity.CreateUser(ctx, identity.RegisterCommand{
			PhoneNumber: u.phone, FullName: u.name, Password: SeedPassword, PrivacyPolicyVersion: cfg.PrivacyPolicy,
		}, u.role)
		if errors.Is(err, identity.ErrPhoneNumberTaken) {
			continue
		}
		if err != nil {
			return fmt.Errorf("seed %s: %w", u.role, err)
		}
		phone, _ := identity.ParsePhoneNumber(u.phone)
		logger.InfoContext(ctx, "seeded user", slog.String(logkey.Role, string(u.role)), slog.Any(logkey.PhoneNumber, phone))
	}
	return nil
}

func connect(ctx context.Context, cfg Config) (*postgres.DB, error) {
	return postgres.Connect(ctx, postgres.Config{
		URL:                    cfg.DB.URL,
		MaxConns:               cfg.DB.MaxConns,
		ConnectTimeout:         cfg.DB.ConnectTimeout,
		StatementTimeout:       cfg.DB.StatementTimeout,
		LockTimeout:            cfg.DB.LockTimeout,
		IdleInTxSessionTimeout: cfg.DB.IdleInTxSessionTimeout,
	})
}
