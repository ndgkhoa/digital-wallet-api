package redis_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/redis"
)

func TestNewClient(t *testing.T) {
	t.Parallel()
	client, err := redis.NewClient(redis.Config{URL: "redis://localhost:6379/2", DialTimeout: 2 * time.Second, ReadTimeout: time.Second})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	require.Equal(t, 2, client.Options().DB)
	require.Equal(t, 1, client.Options().DialerRetries)
	require.Equal(t, time.Second, client.Options().ReadTimeout)

	_, err = redis.NewClient(redis.Config{})
	require.ErrorContains(t, err, "needs a URL")
	_, err = redis.NewClient(redis.Config{URL: "http://not-redis"})
	require.ErrorContains(t, err, "parse redis URL")
	_, err = redis.NewClient(redis.Config{URL: "redis://:s3cret-pass@localhost:port/0"})
	require.ErrorContains(t, err, "parse redis URL")
	require.NotContains(t, err.Error(), "s3cret-pass", "the error must not quote the password")
}
