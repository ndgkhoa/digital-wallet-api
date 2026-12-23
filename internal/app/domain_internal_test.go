package app

import (
	"log/slog"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

func TestNewDomain_BuildsTheServicesFromConfig(t *testing.T) {
	t.Setenv("WALLET_DB_URL", "postgres://unused")
	t.Setenv("WALLET_REDIS_URL", "redis://127.0.0.1:1/0")
	t.Setenv("WALLET_BANK_URL", "http://127.0.0.1:1")
	t.Setenv("WALLET_BANK_CALLBACK_SECRET", "bank-callback-secret-0123456789ab")
	t.Setenv("WALLET_BANK_ACCOUNT_KEYS", "a1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	t.Setenv("WALLET_BANK_ACCOUNT_ACTIVE_KEY_ID", "a1")
	t.Setenv("WALLET_BANK_ACCOUNT_LOOKUP_KEY", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	t.Setenv("WALLET_WEBHOOK_SECRET_KEYS", "w1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	t.Setenv("WALLET_WEBHOOK_SECRET_ACTIVE_KEY_ID", "w1")
	t.Setenv("WALLET_AUTH_SIGNING_KEYS", "k1:"+testSeed)
	t.Setenv("WALLET_AUTH_ACTIVE_KEY_ID", "k1")
	t.Setenv("WALLET_AUTH_PIN_KEYS", "p1:"+testSeed)
	t.Setenv("WALLET_AUTH_PIN_ACTIVE_KEY_ID", "p1")
	cfg, err := LoadConfig()
	require.NoError(t, err)
	db := testkit.Postgres(t).Connect(t)

	d, err := newDomain(t.Context(), cfg, db, prometheus.NewRegistry(), slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	require.NotNil(t, d.identity)
	require.NotNil(t, d.limiter)
	require.NoError(t, d.close())

	tests := []struct {
		name    string
		change  func(*Config)
		wantErr string
	}{
		{name: "redis URL", change: func(c *Config) { c.Redis.URL = "not a url" }, wantErr: "parse redis URL"},
		{name: "signing keys", change: func(c *Config) { c.Auth.ActiveKeyID = "missing" }, wantErr: "WALLET_AUTH_SIGNING_KEYS"},
		{name: "token issuer", change: func(c *Config) { c.Auth.Issuer = "" }, wantErr: "issuer"},
		{name: "PIN keys", change: func(c *Config) { c.Auth.PINActiveKeyID = "missing" }, wantErr: "WALLET_AUTH_PIN_KEYS"},
		{name: "session TTL", change: func(c *Config) { c.Auth.SessionTTL = 0 }, wantErr: "session TTL"},
		{name: "time zone", change: func(c *Config) { c.BusinessTimezone = "Mars/Olympus_Mons" }, wantErr: "Mars/Olympus_Mons"},
		{name: "fee policy", change: func(c *Config) { c.Money.TransferFee.Flat, c.Money.TransferFee.BasisPoints = 1, 1 }, wantErr: "flat or a percentage"},
		{name: "limits order", change: func(c *Config) { c.Money.Limits.Daily = 1 }, wantErr: "limits"},
		{name: "lease", change: func(c *Config) { c.Money.IdempotencyLease = 0 }, wantErr: "lease"},
		{name: "bank URL", change: func(c *Config) { c.Bank.URL = "not a url" }, wantErr: "base URL"},
		{name: "account keys", change: func(c *Config) { c.Bank.AccountActiveKeyID = "missing" }, wantErr: "WALLET_BANK_ACCOUNT_KEYS"},
		{name: "webhook keys", change: func(c *Config) { c.Webhook.SecretActiveKeyID = "missing" }, wantErr: "WALLET_WEBHOOK_SECRET_KEYS"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			broken := cfg
			tt.change(&broken)

			_, err := newDomain(t.Context(), broken, db, prometheus.NewRegistry(), slog.New(slog.DiscardHandler))

			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}
