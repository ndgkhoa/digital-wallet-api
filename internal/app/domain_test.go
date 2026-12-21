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

	for name, tt := range map[string]struct {
		change func(*Config)
		want   string
	}{
		"redis URL":    {func(c *Config) { c.Redis.URL = "not a url" }, "parse redis URL"},
		"signing keys": {func(c *Config) { c.Auth.ActiveKeyID = "missing" }, "WALLET_AUTH_SIGNING_KEYS"},
		"token issuer": {func(c *Config) { c.Auth.Issuer = "" }, "issuer"},
		"PIN keys":     {func(c *Config) { c.Auth.PINActiveKeyID = "missing" }, "WALLET_AUTH_PIN_KEYS"},
		"session TTL":  {func(c *Config) { c.Auth.SessionTTL = 0 }, "session TTL"},
		"time zone":    {func(c *Config) { c.BusinessTimezone = "Mars/Olympus_Mons" }, "Mars/Olympus_Mons"},
		"fee policy":   {func(c *Config) { c.Money.TransferFee.Flat, c.Money.TransferFee.BasisPoints = 1, 1 }, "flat or a percentage"},
		"limits order": {func(c *Config) { c.Money.Limits.Daily = 1 }, "limits"},
		"lease":        {func(c *Config) { c.Money.IdempotencyLease = 0 }, "lease"},
	} {
		broken := cfg
		tt.change(&broken)
		_, err := newDomain(t.Context(), broken, db, prometheus.NewRegistry(), slog.New(slog.DiscardHandler))
		require.ErrorContains(t, err, tt.want, name)
	}
}
