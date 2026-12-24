package jobs

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// Delays measure the waits the webhook and withdrawal objectives are about.
type Delays struct {
	Webhook    prometheus.Histogram
	Withdrawal prometheus.Histogram
}

func NewDelays() Delays {
	return Delays{
		Webhook: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "wallet_webhook_delivery_delay_seconds",
			Help:    "From a delivery's job being queued to the endpoint's 2xx, for deliveries the first try delivered.",
			Buckets: []float64{1, 5, 15, 30, 60, 120, 300},
		}),
		Withdrawal: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "wallet_funding_withdrawal_report_delay_seconds",
			Help:    "From the bank's callback on a withdrawal to the withdrawal's final state.",
			Buckets: []float64{10, 60, 300, 900, 1800, 3600},
		}),
	}
}

func (d Delays) Collectors() []prometheus.Collector {
	return []prometheus.Collector{d.Webhook, d.Withdrawal}
}

// observeSince skips a nil histogram: a client that only inserts measures nothing.
func observeSince(h prometheus.Histogram, from time.Time) {
	if h != nil {
		h.Observe(time.Since(from).Seconds())
	}
}
