# Service level objectives

What "working well" means, in numbers. Alerts, load-test thresholds and the release checklist all use these. Method from the [Google SRE workbook](https://sre.google/workbook/implementing-slos/) and [alerting on SLOs](https://sre.google/workbook/alerting-on-slos/).

## Objectives (30-day window)

| User journey | Indicator | Objective |
|---|---|---|
| Move money (`POST` transfers, withdrawals, holds, captures, refunds) | requests without a 5xx response | 99.9% |
| Move money | requests answered within 300 ms | 99% |
| Read (balance, statement, lists) | requests without a 5xx response | 99.9% |
| Read | requests answered within 150 ms | 99% |
| Withdrawal settled | withdrawals that reach a final state within 15 min of the bank's answer | 99% |
| Webhook delivered | events delivered within 60 s, when the receiver is up | 99% |
| Ledger correct | daily `ledger.Verify` runs that pass | 100% |
| Reconciliation done | daily runs finished by 06:00 business time | 99% |

4xx responses are not failures: they are the client's mistake.

The first four objectives have SLIs in `deploy/prometheus/recording.yml` and burn-rate alerts; the ledger has its gauge. Withdrawal settled, webhook delivered and reconciliation done have no SLI yet: an alert covers each failure (a withdrawal processing for 30 minutes, a job waiting 10 minutes, a break older than a day), not the ratio.

## Alerts
- Multi-window burn rate: page when the error budget burns 14.4× too fast over 1 hour and 5 minutes; open a ticket at 6× over 6 hours and 30 minutes.
- `ledger.Verify` failing, money stuck in a suspense account longer than a day, or a withdrawal in `processing` longer than 30 minutes pages at once, whatever the budget. `wallet worker` exports `wallet_funding_suspense_balance_minor` and `wallet_funding_withdrawal_oldest_unsettled_seconds{status}` for these; take `max` across workers, since each reports the same database.
- A settlement break unresolved for more than a day opens a ticket; the bank's circuit breaker open for 5 minutes, or the service or worker missing from Prometheus for 5 minutes, pages.
- Moving money counts the merchants' gRPC payment calls (create, capture, release, refund) with the HTTP ones; a gRPC status that is the server's fault (`Internal`, `Unknown`, `Unavailable`, `DataLoss`, `DeadlineExceeded`) is an error, as a 5xx is.
- A job due for more than 10 minutes without a worker pages (`wallet_job_oldest_waiting_seconds`, from the worker); a job River gave up, rate limits bypassed while Redis is down, or requests waiting for Postgres connections (`wallet_db_pool_empty_acquire_wait_seconds_total`) open a ticket.
- Rules live in `deploy/prometheus/alerts.yml`, the SLIs they compare in `deploy/prometheus/recording.yml`; each alert links to its section of `docs/runbook.md`. `make lint-alerts` checks both and runs `alerts_test.yml`, in CI too.

## Error budget policy
Applies once the service runs in production: while the budget is spent, only reliability work and fixes are merged, and an incident that uses more than 20% of it gets a report.

## Load-test targets
The k6 thresholds in `test/load/` use the latency objectives above, measured on the compose stack on one machine, at 100 requests per second for 10 minutes; `docs/benchmarks.md` explains why not 200. Numbers from load tests are recorded in `docs/benchmarks.md` with the hardware.
