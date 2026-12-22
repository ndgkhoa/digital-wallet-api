package app

import (
	"context"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/ndgkhoa/digital-wallet-api/internal/funding"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
)

// scrapeTimeout keeps a slow database from holding a Prometheus scrape open.
const scrapeTimeout = 2 * time.Second

type unsettledReader interface {
	Unsettled(ctx context.Context) ([]funding.Unsettled, error)
	Failed(ctx context.Context) (int64, error)
}

type accountReader interface {
	SystemAccount(ctx context.Context, code ledger.SystemAccount, currency money.Currency) (*ledger.Account, error)
}

// fundingCollector reads money waiting on operators or the bank, per scrape.
type fundingCollector struct {
	withdrawals unsettledReader
	accounts    accountReader
	clock       clock.Clock
	suspense    *prometheus.Desc
	unsettled   *prometheus.Desc
	oldest      *prometheus.Desc
	failed      *prometheus.Desc
}

func newFundingCollector(withdrawals unsettledReader, accounts accountReader, clk clock.Clock) *fundingCollector {
	return &fundingCollector{
		withdrawals: withdrawals, accounts: accounts, clock: clk,
		suspense: prometheus.NewDesc("wallet_funding_suspense_balance_minor",
			"Money held in suspense for operators, in minor units.", []string{"currency"}, nil),
		unsettled: prometheus.NewDesc("wallet_funding_withdrawals_unsettled",
			"Withdrawals not yet settled or failed, by status.", []string{"status"}, nil),
		oldest: prometheus.NewDesc("wallet_funding_withdrawal_oldest_unsettled_seconds",
			"Age of the oldest withdrawal not yet settled or failed, by status.", []string{"status"}, nil),
		failed: prometheus.NewDesc("wallet_funding_withdrawals_failed_total",
			"Withdrawals the bank refused or failed, with the money back in the wallet.", nil, nil),
	}
}

func (c *fundingCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.suspense
	ch <- c.unsettled
	ch <- c.oldest
	ch <- c.failed
}

// Collect reports a failed read as an error, never as a zero.
func (c *fundingCollector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), scrapeTimeout)
	defer cancel()
	if account, err := c.accounts.SystemAccount(ctx, ledger.Suspense, money.VND); err != nil {
		ch <- prometheus.NewInvalidMetric(c.suspense, err)
	} else if balance, err := account.Balance(); err != nil {
		ch <- prometheus.NewInvalidMetric(c.suspense, err)
	} else {
		ch <- prometheus.MustNewConstMetric(c.suspense, prometheus.GaugeValue, float64(balance.Minor()), string(money.VND))
	}
	if failed, err := c.withdrawals.Failed(ctx); err != nil {
		ch <- prometheus.NewInvalidMetric(c.failed, err)
	} else {
		ch <- prometheus.MustNewConstMetric(c.failed, prometheus.CounterValue, float64(failed))
	}
	rows, err := c.withdrawals.Unsettled(ctx)
	if err != nil {
		ch <- prometheus.NewInvalidMetric(c.unsettled, err)
		return
	}
	now := c.clock.Now()
	for _, status := range []funding.WithdrawalStatus{funding.Pending, funding.Processing} {
		var count int64
		var age float64
		for _, row := range rows {
			if row.Status == status {
				count, age = row.Count, now.Sub(row.Oldest).Seconds()
			}
		}
		ch <- prometheus.MustNewConstMetric(c.unsettled, prometheus.GaugeValue, float64(count), string(status))
		ch <- prometheus.MustNewConstMetric(c.oldest, prometheus.GaugeValue, age, string(status))
	}
}
