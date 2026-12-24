package app

import (
	"context"
	"log/slog"
	"runtime"

	"github.com/ndgkhoa/digital-wallet-api/internal/webhook"

	"github.com/jackc/pgx/v5"
	"github.com/prometheus/client_golang/prometheus"
	goredis "github.com/redis/go-redis/v9"
	"github.com/riverqueue/river"

	"github.com/ndgkhoa/digital-wallet-api/internal/audit"
	"github.com/ndgkhoa/digital-wallet-api/internal/bank"
	"github.com/ndgkhoa/digital-wallet-api/internal/funding"
	"github.com/ndgkhoa/digital-wallet-api/internal/hold"
	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/jobs"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/limits"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ratelimit"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/redis"
	"github.com/ndgkhoa/digital-wallet-api/internal/reconcile"
	"github.com/ndgkhoa/digital-wallet-api/internal/transfer"
)

// domain holds the services every adapter shares.
type domain struct {
	clock        clock.Clock
	redis        *goredis.Client
	limiter      *ratelimit.Limiter
	accessTokens *identity.AccessTokens
	identity     *identity.Service
	ledger       *ledger.Service
	transfers    *transfer.Service
	deposits     *funding.Deposits
	withdrawals  *funding.Withdrawals
	holds        *hold.Service
	payments     *hold.Approvals
	reconcile    *reconcile.Service
	webhooks     *webhook.Service
	inbox        *funding.Inbox
	jobs         *river.Client[pgx.Tx]
}

func newDomain(ctx context.Context, cfg Config, db *postgres.DB, registry prometheus.Registerer, logger *slog.Logger) (*domain, error) {
	d := &domain{clock: clock.System{}}
	var err error
	d.redis, err = redis.NewClient(redis.Config{
		URL:          cfg.Redis.URL,
		DialTimeout:  cfg.Redis.DialTimeout,
		ReadTimeout:  cfg.Redis.ReadTimeout,
		WriteTimeout: cfg.Redis.WriteTimeout,
		PoolTimeout:  cfg.Redis.PoolTimeout,
	})
	if err != nil {
		return nil, err
	}
	if d.limiter, err = ratelimit.New(d.redis, registry, "wallet:"); err != nil {
		return nil, d.closeAfter(err)
	}
	keys, err := cfg.Auth.signingKeys()
	if err != nil {
		return nil, d.closeAfter(err)
	}
	d.accessTokens, err = identity.NewAccessTokens(identity.TokenConfig{
		Issuer:      cfg.Auth.Issuer,
		Audience:    cfg.Auth.Audience,
		TTL:         cfg.Auth.AccessTokenTTL,
		Keys:        keys,
		ActiveKeyID: cfg.Auth.ActiveKeyID,
	}, d.clock)
	if err != nil {
		return nil, d.closeAfter(err)
	}
	d.ledger, err = ledger.NewService(ledger.Deps{DB: db})
	if err != nil {
		return nil, d.closeAfter(err)
	}
	hasher, err := identity.NewPasswordHasher(identity.RFC9106Params, max(1, runtime.GOMAXPROCS(0)/int(identity.RFC9106Params.Parallelism)))
	if err != nil {
		return nil, d.closeAfter(err)
	}
	pinKeys, err := cfg.Auth.pinKeys()
	if err != nil {
		return nil, d.closeAfter(err)
	}
	pinHasher, err := identity.NewPINHasher(pinKeys, cfg.Auth.PINActiveKeyID, identity.PINParams)
	if err != nil {
		return nil, d.closeAfter(err)
	}
	auditLog, err := audit.NewLog(db, d.clock)
	if err != nil {
		return nil, d.closeAfter(err)
	}
	d.identity, err = identity.NewService(ctx,
		identity.Config{PrivacyPolicyVersion: cfg.PrivacyPolicy, SessionTTL: cfg.Auth.SessionTTL},
		identity.Deps{DB: db, Ledger: d.ledger, Hasher: hasher, PINHasher: pinHasher, AccessTokens: d.accessTokens, Audit: auditLog, Clock: d.clock},
	)
	if err != nil {
		return nil, d.closeAfter(err)
	}
	services, err := newJobServices(cfg, db, d.ledger, registry, logger, d.clock)
	if err != nil {
		return nil, d.closeAfter(err)
	}
	d.deposits, d.holds, d.reconcile = services.deposits, services.holds, services.reconcile
	if d.payments, err = hold.NewApprovals(d.holds, d.identity); err != nil {
		return nil, d.closeAfter(err)
	}
	if d.jobs, err = jobs.NewClient(db.Pool(), logger, jobs.Config{}, services.workers()); err != nil {
		return nil, d.closeAfter(err)
	}
	services.webhookJobs.Attach(d.jobs)
	d.webhooks = services.webhooks
	if err := d.newMoneyServices(cfg, db, services); err != nil {
		return nil, d.closeAfter(err)
	}
	return d, nil
}

// newMoneyServices builds the services sharing keys, limits and events.
func (d *domain) newMoneyServices(cfg Config, db *postgres.DB, services jobServices) error {
	keys, checker, accounts := services.keys, services.limits, services.accounts
	fees, err := cfg.Money.fees()
	if err != nil {
		return err
	}
	events := jobs.NewEvents(d.jobs)
	if d.inbox, err = funding.NewInbox(funding.InboxDeps{DB: db, Events: events, Clock: d.clock}); err != nil {
		return err
	}
	d.transfers, err = transfer.NewService(
		transfer.Config{Fees: fees, Limits: checker, MaxAmount: cfg.Money.MaxAmount},
		transfer.Deps{DB: db, Ledger: d.ledger, Identity: d.identity, Keys: keys, Events: events, Clock: d.clock},
	)
	if err != nil {
		return err
	}
	d.withdrawals, err = funding.NewWithdrawals(
		funding.WithdrawalsConfig{MaxAmount: cfg.Money.MaxAmount, Limits: checker},
		funding.WithdrawalsDeps{DB: db, Ledger: d.ledger, Identity: d.identity, Keys: keys, Events: events, Accounts: accounts, Clock: d.clock},
	)
	return err
}

func (d *domain) close() error {
	return d.redis.Close()
}

func (d *domain) closeAfter(err error) error {
	_ = d.redis.Close()
	return err
}

// jobServices are built by serve, which inserts their jobs, and by the worker, which runs them.
type jobServices struct {
	deposits  *funding.Deposits
	payouts   *funding.Payouts
	holds     *hold.Service
	accounts  *funding.AccountCipher
	keys      *idempotency.Keys
	limits    *limits.Checker
	reconcile *reconcile.Service
	webhooks  *webhook.Service
	// webhookJobs reaches River once its client exists, which needs the webhook worker first.
	webhookJobs *jobs.LateEvents
}

func newJobServices(cfg Config, db *postgres.DB, ledgerService *ledger.Service, registry prometheus.Registerer, logger *slog.Logger, clk clock.Clock) (jobServices, error) {
	client, err := bank.NewClient(bank.Defaults(cfg.Bank.URL), registry, logger)
	if err != nil {
		return jobServices{}, err
	}
	keys, lookup, err := cfg.Bank.accountKeys()
	if err != nil {
		return jobServices{}, err
	}
	s := jobServices{}
	if s.accounts, err = funding.NewAccountCipher(keys, cfg.Bank.AccountActiveKeyID, lookup); err != nil {
		return jobServices{}, err
	}
	wallets, err := identity.NewWallets(db)
	if err != nil {
		return jobServices{}, err
	}
	if s.deposits, err = funding.NewDeposits(funding.DepositsDeps{DB: db, Ledger: ledgerService, Wallets: wallets, Bank: client, Clock: clk}); err != nil {
		return jobServices{}, err
	}
	if s.payouts, err = funding.NewPayouts(funding.PayoutsDeps{DB: db, Ledger: ledgerService, Bank: client, Accounts: s.accounts, Clock: clk}); err != nil {
		return jobServices{}, err
	}
	if s.keys, err = idempotency.NewKeys(db, clk, cfg.Money.IdempotencyLease); err != nil {
		return jobServices{}, err
	}
	calendar, err := clock.NewCalendar(cfg.BusinessTimezone)
	if err != nil {
		return jobServices{}, err
	}
	if s.limits, err = limits.NewChecker(cfg.Money.walletLimits(), calendar); err != nil {
		return jobServices{}, err
	}
	secrets, err := cfg.Webhook.keyring(cfg.Env)
	if err != nil {
		return jobServices{}, err
	}
	s.webhookJobs = &jobs.LateEvents{}
	s.webhooks, err = webhook.NewService(webhook.Config{AllowHTTP: cfg.Webhook.AllowPrivateNetworks}, webhook.Deps{
		DB: db, Secrets: secrets, Jobs: s.webhookJobs, Clock: clk,
		Sender: webhook.NewSender(webhook.SenderConfig{AllowPrivateNetworks: cfg.Webhook.AllowPrivateNetworks}),
	})
	if err != nil {
		return jobServices{}, err
	}
	s.holds, err = hold.NewService(hold.Config{MaxAmount: cfg.Money.MaxAmount, Limits: s.limits},
		hold.Deps{DB: db, Ledger: ledgerService, Wallets: wallets, Keys: s.keys, Events: s.webhooks, Clock: clk})
	if err != nil {
		return jobServices{}, err
	}
	auditLog, err := audit.NewLog(db, clk)
	if err != nil {
		return jobServices{}, err
	}
	staff, err := identity.NewStaff(db)
	if err != nil {
		return jobServices{}, err
	}
	s.reconcile, err = reconcile.NewService(reconcile.Deps{
		DB: db, Ledger: ledgerService, Bank: client, Staff: staff, Audit: auditLog, Keys: s.keys, Calendar: calendar, Clock: clk,
	})
	return s, err
}

func (s jobServices) workers() jobs.Workers {
	return jobs.Workers{Deposits: s.deposits, Payouts: s.payouts, Holds: s.holds, Webhooks: s.webhooks}
}
