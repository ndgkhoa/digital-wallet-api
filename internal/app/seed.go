package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/sync/errgroup"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry/logkey"
)

// SeedPassword and SeedPIN belong to every seeded user, in local and test only.
const (
	SeedPassword = "seed-password-1"
	SeedPIN      = "147258"
	// SeedMerchantIdentity is the URI `wallet certs` puts in the sample merchant's client certificate.
	SeedMerchantIdentity = "spiffe://digital-wallet-api/merchant/sample-shop"
)

const (
	loadCustomerBalance = 1_000_000
	maxLoadCustomers    = 10_000
	seedWorkers         = 4
)

var seedUsers = []struct {
	phone   string
	name    string
	role    identity.Role
	balance int64
}{
	{"0900000001", "Khách hàng Một", identity.RoleCustomer, 10_000_000},
	{"0900000002", "Khách hàng Hai", identity.RoleCustomer, 10_000_000},
	{"0900000003", "Cửa hàng Mẫu", identity.RoleCustomer, 0},
	{"0900000004", "Nhân viên Hỗ trợ", identity.RoleSupport, 0},
	{"0900000005", "Nhân viên Vận hành", identity.RoleOperator, 0},
	{"0900000006", "Quản trị viên", identity.RoleAdmin, 0},
	{"0900000007", "Cửa hàng Thanh toán", identity.RoleMerchant, 0},
}

// SeedOptions adds load-test customers: 0910000000 and up, each with 1,000,000 VND.
type SeedOptions struct {
	Customers int
}

// Seed creates sample users once; running it again changes nothing.
func Seed(ctx context.Context, cfg Config, info Info, opts SeedOptions) (err error) {
	if opts.Customers < 0 || opts.Customers > maxLoadCustomers {
		return fmt.Errorf("seed at most %d load-test customers", maxLoadCustomers)
	}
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
	d, err := newDomain(ctx, cfg, db, telemetry.NewRegistry(), logger)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, d.close()) }()
	for _, u := range seedUsers {
		if err := seedUser(ctx, cfg, db, d, logger, u.phone, u.name, u.role, u.balance); err != nil {
			return fmt.Errorf("seed %s %s: %w", u.role, u.phone, err)
		}
	}
	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(seedWorkers)
	for i := range opts.Customers {
		phone := fmt.Sprintf("091%07d", i)
		group.Go(func() error {
			return seedUser(groupCtx, cfg, db, d, logger, phone, "Khách hàng tải", identity.RoleCustomer, loadCustomerBalance)
		})
	}
	if err := group.Wait(); err != nil {
		return fmt.Errorf("seed load-test customers: %w", err)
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

// seedUser is idempotent: the deposit reference is the phone number.
func seedUser(ctx context.Context, cfg Config, db *postgres.DB, d *domain, logger *slog.Logger, phone, name string, role identity.Role, balance int64) error {
	_, err := d.identity.CreateUser(ctx, identity.RegisterCommand{
		PhoneNumber: phone, FullName: name, Password: SeedPassword, PrivacyPolicyVersion: cfg.PrivacyPolicy,
	}, role)
	if err != nil && !errors.Is(err, identity.ErrPhoneNumberTaken) {
		return err
	}
	wallet, err := d.identity.FindWallet(ctx, identity.WalletRef{PhoneNumber: phone})
	if err != nil {
		return err
	}
	actor := identity.Actor{UserID: wallet.UserID, SessionID: ids.New(), Role: role}
	if err := d.identity.SetPIN(ctx, actor, identity.SetPINCommand{Password: SeedPassword, PIN: SeedPIN}); err != nil {
		return err
	}
	if role == identity.RoleMerchant {
		if err := d.identity.BindMerchant(ctx, wallet.UserID, SeedMerchantIdentity); err != nil {
			return err
		}
	}
	if balance > 0 {
		if err := seedDeposit(ctx, db, d.ledger, wallet.AccountID, phone, balance); err != nil && !errors.Is(err, ledger.ErrDuplicateEntry) {
			return err
		}
	}
	number, _ := identity.ParsePhoneNumber(phone)
	logger.InfoContext(ctx, "seeded user", slog.String(logkey.Role, string(role)), slog.Any(logkey.PhoneNumber, number))
	return nil
}

func seedDeposit(ctx context.Context, db *postgres.DB, ledgerService *ledger.Service, accountID uuid.UUID, reference string, minor int64) error {
	bank, err := ledgerService.SystemAccount(ctx, ledger.Shard(ledger.BankSettlement, accountID), money.VND)
	if err != nil {
		return err
	}
	amount, err := money.New(minor, money.VND)
	if err != nil {
		return err
	}
	entry, err := ledger.NewEntry(ids.New(), "seed_deposit", reference, ledger.Debit(bank.ID(), amount), ledger.Credit(accountID, amount))
	if err != nil {
		return err
	}
	return db.InTx(ctx, func(tx pgx.Tx) error {
		_, err := ledgerService.Post(ctx, tx, entry)
		return err
	})
}
