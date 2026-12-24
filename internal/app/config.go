// Package app is the composition root that wires and runs the service.
package app

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/caarlos0/env/v11"

	"github.com/ndgkhoa/digital-wallet-api/internal/funding"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/limits"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/sealing"
	"github.com/ndgkhoa/digital-wallet-api/internal/transfer"
)

type Config struct {
	Env              Environment `env:"WALLET_ENV" envDefault:"local"`
	LogLevel         slog.Level  `env:"WALLET_LOG_LEVEL" envDefault:"info"`
	BusinessTimezone string      `env:"WALLET_BUSINESS_TIMEZONE" envDefault:"Asia/Ho_Chi_Minh"`
	OTLPEndpoint     string      `env:"OTEL_EXPORTER_OTLP_ENDPOINT"`
	PrivacyPolicy    string      `env:"WALLET_PRIVACY_POLICY_VERSION" envDefault:"2026-01"`

	HTTP    HTTPConfig    `envPrefix:"WALLET_HTTP_"`
	Admin   AdminConfig   `envPrefix:"WALLET_ADMIN_"`
	DB      DBConfig      `envPrefix:"WALLET_DB_"`
	Redis   RedisConfig   `envPrefix:"WALLET_REDIS_"`
	Auth    AuthConfig    `envPrefix:"WALLET_AUTH_"`
	Money   MoneyConfig   `envPrefix:"WALLET_"`
	Worker  WorkerConfig  `envPrefix:"WALLET_WORKER_"`
	Bank    BankConfig    `envPrefix:"WALLET_BANK_"`
	GRPC    GRPCConfig    `envPrefix:"WALLET_GRPC_"`
	Webhook WebhookConfig `envPrefix:"WALLET_WEBHOOK_"`
}

// WebhookConfig seals merchants' signing secrets; private networks are for local runs and tests only.
type WebhookConfig struct {
	// SecretKeys is key-ID:base64-key pairs that encrypt webhook signing secrets.
	SecretKeys           map[string]string `env:"SECRET_KEYS" envKeyValSeparator:":"`
	SecretActiveKeyID    string            `env:"SECRET_ACTIVE_KEY_ID"`
	AllowPrivateNetworks bool              `env:"ALLOW_PRIVATE_NETWORKS"`
}

// BankConfig is only where the bank is; bank.Defaults fixes its timeouts.
type BankConfig struct {
	URL            string `env:"URL"`
	CallbackSecret string `env:"CALLBACK_SECRET"`
	// AccountKeys is key-ID:base64-key pairs that encrypt bank account numbers.
	AccountKeys        map[string]string `env:"ACCOUNT_KEYS" envKeyValSeparator:":"`
	AccountActiveKeyID string            `env:"ACCOUNT_ACTIVE_KEY_ID"`
	AccountLookupKey   string            `env:"ACCOUNT_LOOKUP_KEY"`
}

type HTTPConfig struct {
	Addr              string        `env:"ADDR" envDefault:":8080"`
	ReadHeaderTimeout time.Duration `env:"READ_HEADER_TIMEOUT" envDefault:"5s"`
	ReadTimeout       time.Duration `env:"READ_TIMEOUT" envDefault:"10s"`
	WriteTimeout      time.Duration `env:"WRITE_TIMEOUT" envDefault:"15s"`
	IdleTimeout       time.Duration `env:"IDLE_TIMEOUT" envDefault:"120s"`
	RequestTimeout    time.Duration `env:"REQUEST_TIMEOUT" envDefault:"10s"`
	ShutdownTimeout   time.Duration `env:"SHUTDOWN_TIMEOUT" envDefault:"25s"`
	MaxHeaderBytes    int           `env:"MAX_HEADER_BYTES" envDefault:"8192"`
	BodyLimit         int64         `env:"BODY_LIMIT" envDefault:"65536"`
	TrustedProxies    []string      `env:"TRUSTED_PROXIES"`
}

type AdminConfig struct {
	Addr string `env:"ADDR" envDefault:":8081"`
}

type DBConfig struct {
	URL                    string        `env:"URL"`
	MigrateURL             string        `env:"MIGRATE_URL"`
	MaxConns               int32         `env:"MAX_CONNS" envDefault:"20"`
	ConnectTimeout         time.Duration `env:"CONNECT_TIMEOUT" envDefault:"5s"`
	StatementTimeout       time.Duration `env:"STATEMENT_TIMEOUT" envDefault:"5s"`
	LockTimeout            time.Duration `env:"LOCK_TIMEOUT" envDefault:"2s"`
	IdleInTxSessionTimeout time.Duration `env:"IDLE_IN_TX_SESSION_TIMEOUT" envDefault:"10s"`
}

type RedisConfig struct {
	URL          string        `env:"URL"`
	DialTimeout  time.Duration `env:"DIAL_TIMEOUT" envDefault:"2s"`
	ReadTimeout  time.Duration `env:"READ_TIMEOUT" envDefault:"500ms"`
	WriteTimeout time.Duration `env:"WRITE_TIMEOUT" envDefault:"500ms"`
	PoolTimeout  time.Duration `env:"POOL_TIMEOUT" envDefault:"1s"`
}

type AuthConfig struct {
	Issuer         string        `env:"ISSUER" envDefault:"digital-wallet-api"`
	Audience       string        `env:"AUDIENCE" envDefault:"digital-wallet-api"`
	AccessTokenTTL time.Duration `env:"ACCESS_TOKEN_TTL" envDefault:"15m"`
	SessionTTL     time.Duration `env:"SESSION_TTL" envDefault:"720h"`
	// SigningKeys is key-ID:base64-seed pairs, as `wallet keygen` prints them.
	SigningKeys map[string]string `env:"SIGNING_KEYS" envKeyValSeparator:":"`
	ActiveKeyID string            `env:"ACTIVE_KEY_ID"`
	// PINKeys is key-ID:base64-key pairs for the transaction PIN HMAC, in the same format.
	PINKeys        map[string]string `env:"PIN_KEYS" envKeyValSeparator:":"`
	PINActiveKeyID string            `env:"PIN_ACTIVE_KEY_ID"`
}

// MoneyConfig holds the amounts, fees and limits of business-rules.md, in whole dong.
type MoneyConfig struct {
	MaxAmount        int64         `env:"MAX_AMOUNT" envDefault:"1000000000000"`
	IdempotencyLease time.Duration `env:"IDEMPOTENCY_LEASE" envDefault:"30s"`
	TransferFee      FeeConfig     `envPrefix:"TRANSFER_FEE_"`
	Limits           LimitsConfig  `envPrefix:"LIMIT_"`
}

type FeeConfig struct {
	Flat        int64 `env:"FLAT" envDefault:"0"`
	BasisPoints int64 `env:"BPS" envDefault:"0"`
	Min         int64 `env:"MIN" envDefault:"0"`
	Max         int64 `env:"MAX" envDefault:"0"`
}

// LimitsConfig defaults to 100,000,000 VND a month, the State Bank cap for e-wallets.
type LimitsConfig struct {
	PerTransfer int64 `env:"PER_TRANSFER" envDefault:"20000000"`
	Daily       int64 `env:"DAILY" envDefault:"50000000"`
	Monthly     int64 `env:"MONTHLY" envDefault:"100000000"`
}

func LoadConfig() (Config, error) {
	cfg, err := env.ParseAs[Config]()
	if err != nil {
		return Config{}, fmt.Errorf("read configuration: %w", err)
	}
	if err := cfg.validate(); err != nil {
		return Config{}, fmt.Errorf("invalid configuration: %w", err)
	}
	return cfg, nil
}

func (c Config) validate() error {
	var errs []error
	if !c.Env.valid() {
		errs = append(errs, fmt.Errorf("WALLET_ENV must be one of %v", environments))
	}
	if _, err := clock.NewCalendar(c.BusinessTimezone); err != nil {
		errs = append(errs, fmt.Errorf("WALLET_BUSINESS_TIMEZONE: %w", err))
	}
	positive := map[string]time.Duration{
		"WALLET_HTTP_READ_HEADER_TIMEOUT":      c.HTTP.ReadHeaderTimeout,
		"WALLET_HTTP_READ_TIMEOUT":             c.HTTP.ReadTimeout,
		"WALLET_HTTP_WRITE_TIMEOUT":            c.HTTP.WriteTimeout,
		"WALLET_HTTP_IDLE_TIMEOUT":             c.HTTP.IdleTimeout,
		"WALLET_HTTP_REQUEST_TIMEOUT":          c.HTTP.RequestTimeout,
		"WALLET_HTTP_SHUTDOWN_TIMEOUT":         c.HTTP.ShutdownTimeout,
		"WALLET_DB_CONNECT_TIMEOUT":            c.DB.ConnectTimeout,
		"WALLET_DB_STATEMENT_TIMEOUT":          c.DB.StatementTimeout,
		"WALLET_DB_LOCK_TIMEOUT":               c.DB.LockTimeout,
		"WALLET_DB_IDLE_IN_TX_SESSION_TIMEOUT": c.DB.IdleInTxSessionTimeout,
		"WALLET_REDIS_DIAL_TIMEOUT":            c.Redis.DialTimeout,
		"WALLET_REDIS_READ_TIMEOUT":            c.Redis.ReadTimeout,
		"WALLET_REDIS_WRITE_TIMEOUT":           c.Redis.WriteTimeout,
		"WALLET_REDIS_POOL_TIMEOUT":            c.Redis.PoolTimeout,
		"WALLET_AUTH_ACCESS_TOKEN_TTL":         c.Auth.AccessTokenTTL,
		"WALLET_AUTH_SESSION_TTL":              c.Auth.SessionTTL,
	}
	for name, value := range positive {
		if value <= 0 {
			errs = append(errs, fmt.Errorf("%s must be positive", name))
		}
	}
	if c.HTTP.RequestTimeout >= c.HTTP.WriteTimeout {
		errs = append(errs, errors.New("WALLET_HTTP_REQUEST_TIMEOUT must be shorter than WALLET_HTTP_WRITE_TIMEOUT"))
	}
	if err := c.Money.validate(c.HTTP.RequestTimeout); err != nil {
		errs = append(errs, err)
	}
	if c.HTTP.BodyLimit <= 0 || c.HTTP.MaxHeaderBytes <= 0 || c.DB.MaxConns <= 0 {
		errs = append(errs, errors.New("WALLET_HTTP_BODY_LIMIT, WALLET_HTTP_MAX_HEADER_BYTES and WALLET_DB_MAX_CONNS must be positive"))
	}
	return errors.Join(errs...)
}

// requireServeSettings checks what only the serve command needs.
func (c Config) requireServeSettings() error {
	var errs []error
	if c.DB.URL == "" {
		errs = append(errs, errors.New("WALLET_DB_URL is required"))
	}
	if c.Redis.URL == "" {
		errs = append(errs, errors.New("WALLET_REDIS_URL is required"))
	}
	if c.Bank.URL == "" || len(c.Bank.CallbackSecret) < 32 {
		errs = append(errs, errors.New("WALLET_BANK_URL and a WALLET_BANK_CALLBACK_SECRET of at least 32 bytes are required"))
	}
	keys, err := c.Auth.signingKeys()
	if err != nil {
		errs = append(errs, err)
	}
	pinKeys, err := c.Auth.pinKeys()
	if err != nil {
		errs = append(errs, err)
	}
	if c.Env.deployed() {
		errs = append(errs, rejectLocalKeys(keys, pinKeys)...)
		if c.Bank.CallbackSecret == localBankCallbackSecret {
			errs = append(errs, errors.New("WALLET_BANK_CALLBACK_SECRET is the local development secret"))
		}
	}
	return errors.Join(append(errs, c.Bank.requireAccountKeys(c.Env))...)
}

// accountKeys decodes the keys of the account cipher, the lookup key last.
func (b BankConfig) accountKeys() (map[string][]byte, []byte, error) {
	if _, ok := b.AccountKeys[b.AccountActiveKeyID]; !ok {
		return nil, nil, errors.New("WALLET_BANK_ACCOUNT_KEYS must contain WALLET_BANK_ACCOUNT_ACTIVE_KEY_ID")
	}
	keys := make(map[string][]byte, len(b.AccountKeys))
	for id, encoded := range b.AccountKeys {
		key, err := funding.ParseAccountKey(encoded)
		if err != nil {
			return nil, nil, fmt.Errorf("WALLET_BANK_ACCOUNT_KEYS key %q: %w", id, err)
		}
		keys[id] = key
	}
	lookup, err := funding.ParseAccountKey(b.AccountLookupKey)
	if err != nil {
		return nil, nil, fmt.Errorf("WALLET_BANK_ACCOUNT_LOOKUP_KEY: %w", err)
	}
	return keys, lookup, nil
}

// keyring decodes the secret keys; staging and production refuse the local key and private networks.
func (w WebhookConfig) keyring(env Environment) (*sealing.Keyring, error) {
	if w.AllowPrivateNetworks && env != EnvLocal && env != EnvTest {
		return nil, errors.New("WALLET_WEBHOOK_ALLOW_PRIVATE_NETWORKS is for local and test only")
	}
	keys := make(map[string][]byte, len(w.SecretKeys))
	for id, encoded := range w.SecretKeys {
		key, err := sealing.ParseKey(encoded)
		if err != nil {
			return nil, fmt.Errorf("WALLET_WEBHOOK_SECRET_KEYS key %q: %w", id, err)
		}
		if env.deployed() && isLocalKey(key) {
			return nil, fmt.Errorf("WALLET_WEBHOOK_SECRET_KEYS key %q is the local development key", id)
		}
		keys[id] = key
	}
	keyring, err := sealing.NewKeyring(keys, w.SecretActiveKeyID)
	if err != nil {
		return nil, fmt.Errorf("WALLET_WEBHOOK_SECRET_KEYS must contain WALLET_WEBHOOK_SECRET_ACTIVE_KEY_ID: %w", err)
	}
	return keyring, nil
}

// requireAccountKeys refuses the all-zero local keys in staging and production.
func (b BankConfig) requireAccountKeys(env Environment) error {
	keys, lookup, err := b.accountKeys()
	if err != nil || !env.deployed() {
		return err
	}
	var errs []error
	for id, key := range keys {
		if isLocalKey(key) {
			errs = append(errs, fmt.Errorf("WALLET_BANK_ACCOUNT_KEYS key %q is the local development key", id))
		}
	}
	if isLocalKey(lookup) {
		errs = append(errs, errors.New("WALLET_BANK_ACCOUNT_LOOKUP_KEY is the local development key"))
	}
	return errors.Join(errs...)
}

func (a AuthConfig) signingKeys() (map[string]ed25519.PrivateKey, error) {
	if _, ok := a.SigningKeys[a.ActiveKeyID]; !ok {
		return nil, errors.New("WALLET_AUTH_SIGNING_KEYS must contain WALLET_AUTH_ACTIVE_KEY_ID")
	}
	keys := make(map[string]ed25519.PrivateKey, len(a.SigningKeys))
	for id, seed := range a.SigningKeys {
		key, err := identity.ParseSigningKey(seed)
		if err != nil {
			return nil, fmt.Errorf("WALLET_AUTH_SIGNING_KEYS key %q: %w", id, err)
		}
		keys[id] = key
	}
	return keys, nil
}

// requireWorkSettings checks what the worker needs: the database, the bank and its worker pool.
func (c Config) requireWorkSettings() error {
	err := c.requireDBAndBank()
	if c.Worker.Concurrency <= 0 || c.Worker.SoftStopTimeout <= 0 {
		err = errors.Join(err, errors.New("WALLET_WORKER_CONCURRENCY and WALLET_WORKER_SOFT_STOP_TIMEOUT must be positive"))
	}
	return err
}

func (c Config) requireDBAndBank() error {
	if c.DB.URL == "" || c.Bank.URL == "" {
		return errors.New("WALLET_DB_URL and WALLET_BANK_URL are required")
	}
	return nil
}

func (c Config) requireDB() error {
	if c.DB.URL == "" {
		return errors.New("WALLET_DB_URL is required")
	}
	return nil
}

func (c Config) requireMigrateURL() error {
	if c.DB.MigrateURL == "" {
		return errors.New("WALLET_DB_MIGRATE_URL is required")
	}
	return nil
}

func (a AuthConfig) pinKeys() (map[string][]byte, error) {
	if _, ok := a.PINKeys[a.PINActiveKeyID]; !ok {
		return nil, errors.New("WALLET_AUTH_PIN_KEYS must contain WALLET_AUTH_PIN_ACTIVE_KEY_ID")
	}
	keys := make(map[string][]byte, len(a.PINKeys))
	for id, encoded := range a.PINKeys {
		key, err := identity.ParsePINKey(encoded)
		if err != nil {
			return nil, fmt.Errorf("WALLET_AUTH_PIN_KEYS key %q: %w", id, err)
		}
		keys[id] = key
	}
	return keys, nil
}

// rejectLocalKeys keeps the all-zero local keys out of staging and production.
func rejectLocalKeys(signing map[string]ed25519.PrivateKey, pin map[string][]byte) []error {
	var errs []error
	for id, key := range signing {
		if isLocalKey(key.Seed()) {
			errs = append(errs, fmt.Errorf("WALLET_AUTH_SIGNING_KEYS key %q is the local development key", id))
		}
	}
	for id, key := range pin {
		if isLocalKey(key) {
			errs = append(errs, fmt.Errorf("WALLET_AUTH_PIN_KEYS key %q is the local development key", id))
		}
	}
	return errs
}

func (m MoneyConfig) fees() (transfer.FeePolicy, error) {
	return transfer.NewFeePolicy(m.TransferFee.Flat, m.TransferFee.BasisPoints, m.TransferFee.Min, m.TransferFee.Max)
}

func (m MoneyConfig) walletLimits() limits.Limits {
	return limits.Limits{PerTransaction: m.Limits.PerTransfer, Daily: m.Limits.Daily, Monthly: m.Limits.Monthly}
}

// validate keeps the lease longer than a request, so a retry cannot take over a live one.
func (m MoneyConfig) validate(requestTimeout time.Duration) error {
	var errs []error
	if m.MaxAmount <= 0 {
		errs = append(errs, errors.New("WALLET_MAX_AMOUNT must be positive"))
	}
	if m.IdempotencyLease <= requestTimeout {
		errs = append(errs, errors.New("WALLET_IDEMPOTENCY_LEASE must be longer than WALLET_HTTP_REQUEST_TIMEOUT"))
	}
	if _, err := m.fees(); err != nil {
		errs = append(errs, fmt.Errorf("WALLET_TRANSFER_FEE_*: %w", err))
	}
	if err := m.walletLimits().Validate(); err != nil {
		errs = append(errs, fmt.Errorf("WALLET_LIMIT_*: %w", err))
	}
	return errors.Join(errs...)
}
