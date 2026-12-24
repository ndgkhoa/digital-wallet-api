// Package postgres holds the pool, transactions and migrations.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/exaring/otelpgx"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
)

type Config struct {
	URL                    string
	MaxConns               int32
	ConnectTimeout         time.Duration
	StatementTimeout       time.Duration
	LockTimeout            time.Duration
	IdleInTxSessionTimeout time.Duration
}

type DB struct {
	pool *pgxpool.Pool
}

// Connect pings because the pool connects lazily.
func Connect(ctx context.Context, cfg Config) (*DB, error) {
	poolConfig, err := pgxpool.ParseConfig(cfg.URL)
	if err != nil {
		// The parse error can quote the password.
		return nil, errors.New("parse database URL: invalid format")
	}
	poolConfig.MaxConns = cfg.MaxConns
	poolConfig.ConnConfig.ConnectTimeout = cfg.ConnectTimeout
	poolConfig.ConnConfig.Tracer = otelpgx.NewTracer()
	params := poolConfig.ConnConfig.RuntimeParams
	params["application_name"] = "digital-wallet-api"
	params["statement_timeout"] = milliseconds(cfg.StatementTimeout)
	params["lock_timeout"] = milliseconds(cfg.LockTimeout)
	params["idle_in_transaction_session_timeout"] = milliseconds(cfg.IdleInTxSessionTimeout)

	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		return nil, fmt.Errorf("create pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return &DB{pool: pool}, nil
}

func (db *DB) Pool() *pgxpool.Pool {
	return db.pool
}

func (db *DB) Ping(ctx context.Context) error {
	return db.pool.Ping(ctx)
}

func (db *DB) Close() {
	db.pool.Close()
}

func milliseconds(d time.Duration) string {
	return strconv.FormatInt(d.Milliseconds(), 10)
}

// poolCollector reports the connection pool, so running out of connections shows before requests time out.
type poolCollector struct {
	db          *DB
	connections *prometheus.Desc
	max         *prometheus.Desc
	waits       *prometheus.Desc
	waited      *prometheus.Desc
}

// PoolCollector is the pool's metrics, read from pgxpool's statistics on each scrape.
func (db *DB) PoolCollector() prometheus.Collector {
	return &poolCollector{
		db: db,
		connections: prometheus.NewDesc("wallet_db_pool_connections",
			"Connections in the Postgres pool, by state.", []string{"state"}, nil),
		max: prometheus.NewDesc("wallet_db_pool_max_connections", "Most connections the pool may open.", nil, nil),
		waits: prometheus.NewDesc("wallet_db_pool_empty_acquires_total",
			"Acquires that found no idle connection and had to wait.", nil, nil),
		waited: prometheus.NewDesc("wallet_db_pool_empty_acquire_wait_seconds_total",
			"Time acquires spent waiting for a connection.", nil, nil),
	}
}

func (c *poolCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.connections
	ch <- c.max
	ch <- c.waits
	ch <- c.waited
}

func (c *poolCollector) Collect(ch chan<- prometheus.Metric) {
	s := c.db.pool.Stat()
	ch <- prometheus.MustNewConstMetric(c.connections, prometheus.GaugeValue, float64(s.AcquiredConns()), "acquired")
	ch <- prometheus.MustNewConstMetric(c.connections, prometheus.GaugeValue, float64(s.IdleConns()), "idle")
	ch <- prometheus.MustNewConstMetric(c.connections, prometheus.GaugeValue, float64(s.ConstructingConns()), "constructing")
	ch <- prometheus.MustNewConstMetric(c.max, prometheus.GaugeValue, float64(s.MaxConns()))
	ch <- prometheus.MustNewConstMetric(c.waits, prometheus.CounterValue, float64(s.EmptyAcquireCount()))
	ch <- prometheus.MustNewConstMetric(c.waited, prometheus.CounterValue, s.EmptyAcquireWaitTime().Seconds())
}
