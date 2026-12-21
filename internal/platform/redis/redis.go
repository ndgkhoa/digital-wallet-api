// Package redis builds the Redis client, which holds only rate limits.
package redis

import (
	"errors"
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

// NewClient does not connect, so a Redis outage cannot block start-up.
func NewClient(cfg Config) (*goredis.Client, error) {
	if cfg.URL == "" {
		return nil, errors.New("redis needs a URL")
	}
	opts, err := goredis.ParseURL(cfg.URL)
	if err != nil {
		// The parse error can quote the password.
		return nil, errors.New("parse redis URL: invalid format")
	}
	opts.DialTimeout = cfg.DialTimeout
	opts.ReadTimeout = cfg.ReadTimeout
	opts.WriteTimeout = cfg.WriteTimeout
	opts.PoolTimeout = cfg.PoolTimeout
	opts.MaxRetries = -1
	opts.DialerRetries = 1
	return goredis.NewClient(opts), nil
}
