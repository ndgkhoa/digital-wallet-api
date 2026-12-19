// Package ratelimit counts requests in Redis with the generic cell rate algorithm.
package ratelimit

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/go-redis/redis_rate/v10"
	"github.com/prometheus/client_golang/prometheus"
	goredis "github.com/redis/go-redis/v9"
)

var ErrUnavailable = errors.New("rate limit store is unavailable")

type Rule struct {
	Name  string
	Limit redis_rate.Limit
	// FailClosed rejects requests while Redis is down; other rules let them through uncounted.
	FailClosed bool
}

type Result struct {
	Allowed    bool
	Bypassed   bool
	Limit      int
	Remaining  int
	ResetAfter time.Duration
	RetryAfter time.Duration
}

type Limiter struct {
	limiter   *redis_rate.Limiter
	keyPrefix string
	bypassed  *prometheus.CounterVec
}

// New counts under keyPrefix, so several services or tests can share one Redis.
func New(rdb *goredis.Client, registry prometheus.Registerer, keyPrefix string) (*Limiter, error) {
	if rdb == nil || registry == nil {
		return nil, errors.New("rate limiter needs a Redis client and a metrics registry")
	}
	bypassed := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "wallet_ratelimit_bypassed_total",
		Help: "Requests let through uncounted because Redis was unavailable.",
	}, []string{"rule"})
	if err := registry.Register(bypassed); err != nil {
		return nil, fmt.Errorf("register rate limit metrics: %w", err)
	}
	return &Limiter{limiter: redis_rate.NewLimiter(rdb), keyPrefix: keyPrefix, bypassed: bypassed}, nil
}

func (l *Limiter) Allow(ctx context.Context, rule Rule, key string) (Result, error) {
	res, err := l.limiter.Allow(ctx, l.keyPrefix+rule.Name+":"+key, rule.Limit)
	if err != nil {
		if rule.FailClosed {
			return Result{}, fmt.Errorf("%w: rule %s: %w", ErrUnavailable, rule.Name, err)
		}
		l.bypassed.WithLabelValues(rule.Name).Inc()
		return Result{Allowed: true, Bypassed: true}, nil
	}
	return Result{
		Allowed:    res.Allowed > 0,
		Limit:      rule.Limit.Burst,
		Remaining:  res.Remaining,
		ResetAfter: res.ResetAfter,
		RetryAfter: res.RetryAfter,
	}, nil
}
