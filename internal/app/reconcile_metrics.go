package app

import (
	"context"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/reconcile"
)

// breakTypes lists every label, so a type with no breaks reports zero.
var breakTypes = []reconcile.BreakType{
	reconcile.MissingAtBank, reconcile.MissingInLedger, reconcile.AmountDiffers,
	reconcile.ReferenceDiffers, reconcile.Duplicate, reconcile.Timing,
}

type unresolvedReader interface {
	Unresolved(ctx context.Context) ([]reconcile.Unresolved, error)
	Timeliness(ctx context.Context) (reconcile.Timeliness, error)
}

// reconcileCollector reads the breaks operators have not resolved, per scrape.
type reconcileCollector struct {
	breaks     unresolvedReader
	clock      clock.Clock
	unresolved *prometheus.Desc
	oldest     *prometheus.Desc
	days       *prometheus.Desc
}

func newReconcileCollector(breaks unresolvedReader, clk clock.Clock) *reconcileCollector {
	return &reconcileCollector{
		breaks: breaks, clock: clk,
		unresolved: prometheus.NewDesc("wallet_reconcile_breaks_unresolved",
			"Settlement breaks not yet resolved, by type.", []string{"type"}, nil),
		oldest: prometheus.NewDesc("wallet_reconcile_break_oldest_unresolved_seconds",
			"Age of the oldest settlement break not yet resolved, by type.", []string{"type"}, nil),
		days: prometheus.NewDesc("wallet_reconcile_days_total",
			"Business dates due or reconciled, by whether they were reconciled by the deadline.", []string{"on_time"}, nil),
	}
}

func (c *reconcileCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.unresolved
	ch <- c.oldest
	ch <- c.days
}

// Collect reports a failed read as an error, never a zero; reads stand alone.
func (c *reconcileCollector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), scrapeTimeout)
	defer cancel()
	c.collectBreaks(ctx, ch)
	c.collectDays(ctx, ch)
}

func (c *reconcileCollector) collectBreaks(ctx context.Context, ch chan<- prometheus.Metric) {
	rows, err := c.breaks.Unresolved(ctx)
	if err != nil {
		ch <- prometheus.NewInvalidMetric(c.unresolved, err)
		return
	}
	now := c.clock.Now()
	for _, t := range breakTypes {
		var count int64
		var age float64
		for _, row := range rows {
			if row.Type == t {
				count, age = row.Count, now.Sub(row.Oldest).Seconds()
			}
		}
		ch <- prometheus.MustNewConstMetric(c.unresolved, prometheus.GaugeValue, float64(count), string(t))
		ch <- prometheus.MustNewConstMetric(c.oldest, prometheus.GaugeValue, age, string(t))
	}
}

func (c *reconcileCollector) collectDays(ctx context.Context, ch chan<- prometheus.Metric) {
	days, err := c.breaks.Timeliness(ctx)
	if err != nil {
		ch <- prometheus.NewInvalidMetric(c.days, err)
		return
	}
	ch <- prometheus.MustNewConstMetric(c.days, prometheus.CounterValue, float64(days.OnTime), "true")
	ch <- prometheus.MustNewConstMetric(c.days, prometheus.CounterValue, float64(days.Days-days.OnTime), "false")
}
