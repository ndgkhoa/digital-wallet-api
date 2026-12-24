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
	"github.com/ndgkhoa/digital-wallet-api/internal/sample"
)

// seedWorkers bounds how many load-test customers are seeded at once.
const seedWorkers = 4

// SeedOptions adds load-test customers, numbered and funded as internal/sample/data.json says.
type SeedOptions struct {
	Customers int
}

// Seed creates sample users once; running it again changes nothing.
func Seed(ctx context.Context, cfg Config, info Info, opts SeedOptions) (err error) {
	samples := sample.Get()
	if opts.Customers < 0 || opts.Customers > samples.LoadCustomers.Max {
		return fmt.Errorf("seed at most %d load-test customers", samples.LoadCustomers.Max)
	}
	if cfg.Env.deployed() {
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
	seed := seeder{cfg: cfg, db: db, d: d, logger: logger}
	for _, u := range samples.Users {
		if err := seed.user(ctx, u); err != nil {
			return fmt.Errorf("seed %s %s: %w", u.Role, u.Phone, err)
		}
	}
	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(seedWorkers)
	for i := range opts.Customers {
		u := sample.User{
			Phone: sample.LoadCustomerPhone(i), Name: samples.LoadCustomers.Name,
			Role: string(identity.RoleCustomer), Balance: samples.LoadCustomers.Balance,
		}
		group.Go(func() error { return seed.user(groupCtx, u) })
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

// seeder creates sample users through the real services.
type seeder struct {
	cfg    Config
	db     *postgres.DB
	d      *domain
	logger *slog.Logger
}

// user is idempotent: the deposit reference is the phone number.
func (s seeder) user(ctx context.Context, u sample.User) error {
	cfg, d, phone, role := s.cfg, s.d, u.Phone, identity.Role(u.Role)
	_, err := d.identity.CreateUser(ctx, identity.RegisterCommand{
		PhoneNumber: phone, FullName: u.Name, Password: sample.Password(), PrivacyPolicyVersion: cfg.PrivacyPolicy,
	}, role)
	if err != nil && !errors.Is(err, identity.ErrPhoneNumberTaken) {
		return err
	}
	wallet, err := d.identity.FindWallet(ctx, identity.WalletRef{PhoneNumber: phone})
	if err != nil {
		return err
	}
	actor := identity.Actor{UserID: wallet.UserID, SessionID: ids.New(), Role: role}
	if err := d.identity.SetPIN(ctx, actor, identity.SetPINCommand{Password: sample.Password(), PIN: sample.PIN()}); err != nil {
		return err
	}
	if role == identity.RoleMerchant {
		if err := d.identity.BindMerchant(ctx, wallet.UserID, sample.Get().MerchantIdentity); err != nil {
			return err
		}
	}
	if u.Balance > 0 {
		if err := s.deposit(ctx, wallet.AccountID, phone, u.Balance); err != nil && !errors.Is(err, ledger.ErrDuplicateEntry) {
			return err
		}
	}
	number, _ := identity.ParsePhoneNumber(phone)
	s.logger.InfoContext(ctx, "seeded user", slog.String(logkey.Role, string(role)), slog.Any(logkey.PhoneNumber, number))
	return nil
}

func (s seeder) deposit(ctx context.Context, accountID uuid.UUID, reference string, minor int64) error {
	bank, err := s.d.ledger.SystemAccount(ctx, ledger.Shard(ledger.BankSettlement, accountID), money.VND)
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
	return s.db.InTx(ctx, func(tx pgx.Tx) error {
		_, err := s.d.ledger.Post(ctx, tx, entry)
		return err
	})
}
