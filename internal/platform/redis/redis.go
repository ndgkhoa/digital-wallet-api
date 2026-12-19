// Package redis builds the Redis client, which holds only rate limits.
package redis

import (
	"errors"
	"fmt"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

type Config struct {
	URL          string
	DialTimeout  time.Duration
	ReadTimeout  time.Duration
	WriteTimeout time.Duration
	PoolTimeout  time.Duration
}

// NewClient does not connect: Redis being down must not stop the service from starting.
func NewClient(cfg Config) (*goredis.Client, error) {
	if cfg.URL == "" {
		return nil, errors.New("redis needs a URL")
	}
	opts, err := goredis.ParseURL(cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("parse redis URL: %w", err)
	}
	opts.DialTimeout = cfg.DialTimeout
	opts.ReadTimeout = cfg.ReadTimeout
	opts.WriteTimeout = cfg.WriteTimeout
	opts.PoolTimeout = cfg.PoolTimeout
	opts.MaxRetries = -1
	opts.DialerRetries = 1
	return goredis.NewClient(opts), nil
}
