package app

import (
	"context"
	"log/slog"
	"runtime"

	"github.com/jackc/pgx/v5"
	"github.com/prometheus/client_golang/prometheus"
	goredis "github.com/redis/go-redis/v9"
	"github.com/riverqueue/river"

	"github.com/ndgkhoa/digital-wallet-api/internal/bank"
	"github.com/ndgkhoa/digital-wallet-api/internal/funding"
	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/jobs"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/limits"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ratelimit"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/redis"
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
	d.identity, err = identity.NewService(ctx,
		identity.Config{PrivacyPolicyVersion: cfg.PrivacyPolicy, SessionTTL: cfg.Auth.SessionTTL},
		identity.Deps{DB: db, Ledger: d.ledger, Hasher: hasher, PINHasher: pinHasher, AccessTokens: d.accessTokens, Clock: d.clock},
	)
	if err != nil {
		return nil, d.closeAfter(err)
	}
	if d.deposits, err = newDeposits(cfg, db, d.ledger, registry, logger, d.clock); err != nil {
		return nil, d.closeAfter(err)
	}
	if d.jobs, err = jobs.NewClient(db.Pool(), logger, jobs.Config{}, jobs.Workers{Deposits: d.deposits}); err != nil {
		return nil, d.closeAfter(err)
	}
	if d.inbox, err = funding.NewInbox(funding.InboxDeps{DB: db, Events: jobs.NewEvents(d.jobs), Clock: d.clock}); err != nil {
		return nil, d.closeAfter(err)
	}
	if d.transfers, err = newTransfers(cfg, db, d); err != nil {
		return nil, d.closeAfter(err)
	}
	return d, nil
}

func (d *domain) close() error {
	return d.redis.Close()
}

func (d *domain) closeAfter(err error) error {
	_ = d.redis.Close()
	return err
}

// newDeposits is shared: serve records callbacks, the worker confirms them.
func newDeposits(cfg Config, db *postgres.DB, ledgerService *ledger.Service, registry prometheus.Registerer, logger *slog.Logger, clk clock.Clock) (*funding.Deposits, error) {
	client, err := bank.NewClient(bank.Defaults(cfg.Bank.URL), registry, logger)
	if err != nil {
		return nil, err
	}
	wallets, err := identity.NewWallets(db)
	if err != nil {
		return nil, err
	}
	return funding.NewDeposits(funding.DepositsDeps{DB: db, Ledger: ledgerService, Wallets: wallets, Bank: client, Clock: clk})
}

func newTransfers(cfg Config, db *postgres.DB, d *domain) (*transfer.Service, error) {
	keys, err := idempotency.NewKeys(db, d.clock, cfg.Money.IdempotencyLease)
	if err != nil {
		return nil, err
	}
	calendar, err := clock.NewCalendar(cfg.BusinessTimezone)
	if err != nil {
		return nil, err
	}
	checker, err := limits.NewChecker(cfg.Money.walletLimits(), calendar)
	if err != nil {
		return nil, err
	}
	fees, err := cfg.Money.fees()
	if err != nil {
		return nil, err
	}
	return transfer.NewService(
		transfer.Config{Fees: fees, Limits: checker, MaxAmount: cfg.Money.MaxAmount},
		transfer.Deps{DB: db, Ledger: d.ledger, Identity: d.identity, Keys: keys, Events: jobs.NewEvents(d.jobs), Clock: d.clock},
	)
}
