package ratelimit_test

import (
	"strings"
	"testing"
	"time"

	"github.com/go-redis/redis_rate/v10"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ratelimit"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

func newLimiter(tb testing.TB, url string) (*ratelimit.Limiter, *prometheus.Registry) {
	tb.Helper()
	registry := prometheus.NewRegistry()
	var client *goredis.Client
	if url == "" {
		client = testkit.Redis(tb)
	} else {
		client = testkit.RedisAt(tb, url)
	}
	limiter, err := ratelimit.New(client, registry, ids.New().String()+":")
	require.NoError(tb, err)
	return limiter, registry
}

func TestLimiter_AllowsUpToTheBurstThenRejects(t *testing.T) {
	t.Parallel()
	limiter, _ := newLimiter(t, "")
	rule := ratelimit.Rule{Name: ids.New().String(), Limit: redis_rate.Limit{Rate: 3, Burst: 3, Period: time.Minute}}

	for remaining := 2; remaining >= 0; remaining-- {
		res, err := limiter.Allow(t.Context(), rule, "203.0.113.7")
		require.NoError(t, err)
		require.True(t, res.Allowed)
		require.Equal(t, 3, res.Limit)
		require.Equal(t, remaining, res.Remaining)
	}
	res, err := limiter.Allow(t.Context(), rule, "203.0.113.7")
	require.NoError(t, err)
	require.False(t, res.Allowed)
	require.Positive(t, res.RetryAfter)

	other, err := limiter.Allow(t.Context(), rule, "203.0.113.8")
	require.NoError(t, err)
	require.True(t, other.Allowed, "keys are counted apart")
}

func TestLimiter_WhenRedisIsDown(t *testing.T) {
	t.Parallel()
	limiter, registry := newLimiter(t, "redis://127.0.0.1:1")
	open := ratelimit.Rule{Name: "open", Limit: redis_rate.PerMinute(1)}
	closed := ratelimit.Rule{Name: "closed", Limit: redis_rate.PerMinute(1), FailClosed: true}

	res, err := limiter.Allow(t.Context(), open, "k")
	require.NoError(t, err)
	require.Equal(t, ratelimit.Result{Allowed: true, Bypassed: true}, res)
	require.NoError(t, testutil.GatherAndCompare(registry, strings.NewReader(`
# HELP wallet_ratelimit_bypassed_total Requests let through uncounted because Redis was unavailable.
# TYPE wallet_ratelimit_bypassed_total counter
wallet_ratelimit_bypassed_total{rule="open"} 1
`), "wallet_ratelimit_bypassed_total"))

	_, err = limiter.Allow(t.Context(), closed, "k")
	require.ErrorIs(t, err, ratelimit.ErrUnavailable)
}
