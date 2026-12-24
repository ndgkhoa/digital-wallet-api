package postgres

import "github.com/prometheus/client_golang/prometheus"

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
