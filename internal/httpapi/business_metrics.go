package httpapi

import (
	"fmt"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/ndgkhoa/digital-wallet-api/internal/money"
)

// businessMetrics count what customers did, once per request that did it; a replay counts nothing.
type businessMetrics struct {
	transfers      *prometheus.CounterVec
	transferAmount *prometheus.CounterVec
}

func newBusinessMetrics(registerer prometheus.Registerer) (*businessMetrics, error) {
	m := &businessMetrics{
		transfers: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "wallet_transfers_total",
			Help: "Transfers completed, by currency.",
		}, []string{"currency"}),
		transferAmount: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "wallet_transfer_amount_minor_total",
			Help: "Value of the transfers completed, in minor units, by currency.",
		}, []string{"currency"}),
	}
	for _, collector := range []prometheus.Collector{m.transfers, m.transferAmount} {
		if err := registerer.Register(collector); err != nil {
			return nil, fmt.Errorf("register business metrics: %w", err)
		}
	}
	return m, nil
}

func (m *businessMetrics) transferred(amount money.Amount) {
	currency := string(amount.Currency())
	m.transfers.WithLabelValues(currency).Inc()
	m.transferAmount.WithLabelValues(currency).Add(float64(amount.Minor()))
}
