package testkit

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	tcredis "github.com/testcontainers/testcontainers-go/modules/redis"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/redis"
)

const redisImage = "redis:8-alpine"

var redisServer struct {
	once sync.Once
	url  string
	err  error
}

// Redis shares one container; tests keep apart by key.
func Redis(tb testing.TB) *goredis.Client {
	tb.Helper()
	if testing.Short() {
		tb.Skip("needs a Redis container; skipped with -short")
	}
	redisServer.once.Do(func() { redisServer.url, redisServer.err = startRedis() })
	require.NoError(tb, redisServer.err)
	// A loaded machine can take over 500 ms; that would look like Redis down.
	return newRedis(tb, redisServer.url, 5*time.Second)
}

// RedisAt returns a client with the service's timeouts for any address.
func RedisAt(tb testing.TB, url string) *goredis.Client {
	tb.Helper()
	return newRedis(tb, url, 500*time.Millisecond)
}

func newRedis(tb testing.TB, url string, readWrite time.Duration) *goredis.Client {
	tb.Helper()
	client, err := redis.NewClient(redis.Config{
		URL:          url,
		DialTimeout:  2 * time.Second,
		ReadTimeout:  readWrite,
		WriteTimeout: readWrite,
		PoolTimeout:  time.Second,
	})
	require.NoError(tb, err)
	tb.Cleanup(func() { _ = client.Close() })
	return client
}

func startRedis() (string, error) {
	ctx := context.Background()
	container, err := tcredis.Run(ctx, redisImage)
	if err != nil {
		return "", fmt.Errorf("start redis container: %w", err)
	}
	url, err := container.ConnectionString(ctx)
	if err != nil {
		return "", fmt.Errorf("read redis connection string: %w", err)
	}
	return url, nil
}
