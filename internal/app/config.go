// Package app is the composition root that wires and runs the service.
package app

import (
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/caarlos0/env/v11"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
)

var environments = []string{"local", "test", "staging", "production"}

type Config struct {
	Env              string     `env:"WALLET_ENV" envDefault:"local"`
	LogLevel         slog.Level `env:"WALLET_LOG_LEVEL" envDefault:"info"`
	BusinessTimezone string     `env:"WALLET_BUSINESS_TIMEZONE" envDefault:"Asia/Ho_Chi_Minh"`
	OTLPEndpoint     string     `env:"OTEL_EXPORTER_OTLP_ENDPOINT"`

	HTTP  HTTPConfig  `envPrefix:"WALLET_HTTP_"`
	Admin AdminConfig `envPrefix:"WALLET_ADMIN_"`
	DB    DBConfig    `envPrefix:"WALLET_DB_"`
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
	if !slices.Contains(environments, c.Env) {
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
	}
	for name, value := range positive {
		if value <= 0 {
			errs = append(errs, fmt.Errorf("%s must be positive", name))
		}
	}
	if c.HTTP.RequestTimeout >= c.HTTP.WriteTimeout {
		errs = append(errs, errors.New("WALLET_HTTP_REQUEST_TIMEOUT must be shorter than WALLET_HTTP_WRITE_TIMEOUT"))
	}
	if c.HTTP.BodyLimit <= 0 || c.HTTP.MaxHeaderBytes <= 0 || c.DB.MaxConns <= 0 {
		errs = append(errs, errors.New("WALLET_HTTP_BODY_LIMIT, WALLET_HTTP_MAX_HEADER_BYTES and WALLET_DB_MAX_CONNS must be positive"))
	}
	return errors.Join(errs...)
}

func (c Config) requireDatabaseURL() error {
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
