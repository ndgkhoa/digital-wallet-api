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

	cfg.Redis.URL = "not a url"
	_, err = newDomain(t.Context(), cfg, db, prometheus.NewRegistry(), slog.New(slog.DiscardHandler))
	require.ErrorContains(t, err, "parse redis URL")
}
