# Runbook

One section per alert in `deploy/prometheus/alerts.yml`, written from [the template](templates/runbook.md); each alert's `runbook_url` points to its section. Commands assume the compose stack (`make up-observability`): Grafana on `:3000` with the **Wallet overview** dashboard, Prometheus on `:9091`, and `psql` through `docker compose -f deploy/compose.yaml exec postgres psql -U postgres -d wallet`. In production, use the same queries against the production database and Prometheus.

`page` means act now; `ticket` means act within the working day.

## MoveMoneyErrors

### What it means
Transfers, withdrawals or payment approvals are failing with 5xx often enough to spend the month's error budget in about two days (`page`) or five days (`MoveMoneyErrorsSlow`, `ticket`). Customers cannot move money.

### Check first
1. Wallet overview → **HTTP 5xx ratio** and **HTTP requests by route**: which route fails.
2. Loki: `{service_name="digital-wallet-api"} | json | http_response_status_code >= 500` shows the failing requests; each line's `trace_id` opens its trace in Tempo, where the failing span says which dependency answered badly.
3. `wallet:move_money_errors:ratio_rate5m` in Prometheus confirms the rate is still high.

### Fix
| Cause | Action |
|---|---|
| Postgres down or slow (`postgres` readiness check fails, `pgx` spans slow) | Restore Postgres first; requests that got 503 are safe to retry with the same idempotency key. |
| A bad release | Roll back to the previous image. Migrations are forward-only, and the previous release runs against the new schema by design. |
| Redis down | Rate limits fail open except for login; not a cause of 5xx on these routes. Look elsewhere. |

### Escalate
If the cause is not found in 30 minutes, call the owner of the last change and hand over the dashboard link and a failing trace ID.

### After
Open an incident report if the budget burn was real: money could not move.

## MoveMoneyLatency

### What it means
More than 1% of money-moving requests take over 300 ms, fast enough to spend the month's latency budget early. Customers wait; retries may pile up.

### Check first
1. Wallet overview → **HTTP p99 latency by route**.
2. Tempo: search `service.name=digital-wallet-api` with `duration > 300ms`; the longest child span is the cause (a lock wait shows as a slow `UPDATE` or `SELECT ... FOR UPDATE`).
3. `SELECT pid, wait_event_type, wait_event, query FROM pg_stat_activity WHERE state <> 'idle';` shows lock waits.

### Fix
| Cause | Action |
|---|---|
| Lock contention on one account (a hot wallet or system account) | Find the account in the slow spans. System accounts and each merchant's receipts are split into sixteen shards; a single customer wallet receiving many transfers is expected to queue. |
| Postgres CPU or I/O saturated | Scale Postgres; check for a missing index with `EXPLAIN` on the slow query. |
| Argon2 hashing saturating CPU (PIN checks) | Scale the service horizontally; the hash cost is set in `docs/security-and-data-protection.md`. |

### Escalate
If p99 stays above 1 s for 30 minutes, treat it as an outage and page the database owner.

### After
Record the cause and the numbers in `docs/benchmarks.md` if it changed what the service can carry.

## ReadErrors

### What it means
Balance, statement and list requests answer 5xx too often. Customers cannot see their money; nothing is lost.

### Check first
1. Wallet overview → **HTTP 5xx ratio**, filtered to `GET` routes in **HTTP requests by route**.
2. Loki: `{service_name="digital-wallet-api"} | json | http_request_method="GET" | http_response_status_code >= 500`.

### Fix
| Cause | Action |
|---|---|
| Postgres down or slow | As in MoveMoneyErrors. |
| A bad release | Roll back. |

### Escalate
As in MoveMoneyErrors.

### After
Incident report if the budget burn was real.

## ReadLatency

### What it means
More than 1% of reads take over 150 ms.

### Check first
1. Wallet overview → **HTTP p99 latency by route**.
2. Tempo: the slowest `GET` traces; statements and lists read one indexed page, so a slow one usually means a missing index or a long transaction holding a lock.

### Fix
| Cause | Action |
|---|---|
| A query without its index | `EXPLAIN` it; add the index in a migration with `CREATE INDEX CONCURRENTLY`. |
| Postgres saturated | Scale it. |

### Escalate
If reads stay slow for a day, open a ticket for the owner of the slow query.

### After
None unless users complained.

## LedgerInconsistent

### What it means
The hourly ledger check found an account whose balance is not the sum of its postings, or an entry that does not balance. Money may have been created or lost. **Stop and investigate before anything else.**

### Check first
1. Wallet overview → **Ledger inconsistencies**.
2. `wallet verify` (any role that reads; in compose: `docker compose -f deploy/compose.yaml exec worker wallet verify`) logs `mismatched_accounts` and `unbalanced_entries`.
3. The exact queries are `ListBalanceMismatches` and `ListUnbalancedEntries` in `internal/ledger/queries.sql`; run them in `psql` to see the account and entry IDs.

### Fix
| Cause | Action |
|---|---|
| A manual change to `ledger_accounts` or the journal by an owner role | Find it in the Postgres log. **Moves money:** correct it with a reversing entry approved by a second operator; never edit journal rows. |
| A bug in a posting path | Roll back the release that introduced it, then correct with reversing entries once the cause is fixed. |

### Escalate
Always: tell the engineering lead and finance at once, with the account IDs and the time of the first failing check.

### After
Incident report, always.

## SuspenseHeldTooLong

### What it means
A deposit that matched no wallet has sat in `suspense` for more than a day. A customer sent money and does not see it.

### Check first
1. Wallet overview → **Money in suspense**.
2. `SELECT id, reference, amount, created_at FROM deposits WHERE status = 'suspense' ORDER BY created_at;` lists them; the reference the customer wrote is in `reference`.

### Fix
| Cause | Action |
|---|---|
| The customer wrote a wrong or no deposit reference | Find the customer through support and hand the deposit to engineering. **Moves money:** there is no operator tool yet to credit a wallet from suspense, so it is a reviewed entry posted by engineering. |
| The wallet is closed or the sender is unknown | Return the money through the bank; engineering posts the matching entry. |

### Escalate
If the owner cannot be found within five business days, hand the list to finance for return to the sender.

### After
None for a single deposit; a pattern of wrong references is a ticket for the app's deposit screen.

## WithdrawalStuckProcessing

### What it means
A withdrawal has waited more than 30 minutes for the bank's final answer. The customer's money is held in `withdrawals_in_flight`; nothing is lost, but they wait.

### Check first
1. Wallet overview → **Oldest processing withdrawal** and **Bank calls by result**.
2. `SELECT id, reference, updated_at FROM withdrawals WHERE status = 'processing' ORDER BY created_at LIMIT 20;`
3. River: `SELECT kind, state, attempt, errors[array_length(errors, 1)] FROM river_job WHERE kind LIKE 'withdrawal.%' AND state <> 'completed' ORDER BY id DESC LIMIT 20;`

### Fix
| Cause | Action |
|---|---|
| The bank is down or slow (bank calls `unavailable`) | Wait; the job asks again with backoff and pays once. See BankCircuitOpen. |
| No worker runs (`TargetDown` for the worker) | Start the worker; jobs resume where they stopped. |
| The bank says processing for hours | Call the bank with the withdrawal's reference. Never fail it by hand: only the bank's definite answer releases the money. |

### Escalate
After two hours, call the bank's support with the references.

### After
Incident report if withdrawals waited more than four hours.

## BankCircuitOpen

### What it means
Five calls in a row, or half of the last twenty, failed, so the bank client refuses calls for 30 s at a time. Withdrawals and deposit confirmations wait; customers' money is safe.

### Check first
1. Wallet overview → **Bank calls by result**: `unavailable` climbing.
2. The bank's status page, or a direct call to its health endpoint.
3. Loki: `{service_name="digital-wallet-api"} | json | msg="circuit breaker changed state"`.

### Fix
| Cause | Action |
|---|---|
| The bank is down | Wait; the breaker half-opens every 30 s and closes on success. Nothing to do on our side. |
| Our network to the bank is broken (DNS, firewall, certificate) | Fix the network; the breaker closes by itself. |

### Escalate
If the bank is down for more than an hour, tell support so they can answer customers.

### After
None unless withdrawals waited long enough to page WithdrawalStuckProcessing.

## SettlementBreakOlderThanADay

### What it means
A difference between the bank's settlement file and the ledger has waited more than a day for an operator.

### Check first
1. Wallet overview → **Unresolved settlement breaks**.
2. `GET /v1/admin/settlement-breaks?status=open` as an operator lists them, oldest first, with their type.

### Fix
| Cause | Action |
|---|---|
| `timing` that never cleared | The next day's file did not show the record; it is now `missing_at_bank`. Ask the bank. |
| `amount_differs`, `missing_in_ledger`, `missing_at_bank` | Resolve with a reason through `/resolve`. **Moves money:** a correction needs a second operator's `/approve`. |
| `duplicate`, `reference_differs` | Usually the bank's file; resolve with the bank's explanation as the reason. |

### Escalate
A break above 10,000,000 VND, or any older than three days, goes to finance.

### After
None for a single break; the same type every day is a ticket to fix its cause.

## TargetDown

### What it means
Prometheus has not reached the service or the worker for 5 minutes. Either the process is down, or its metrics are, which also silences every other alert based on them.

### Check first
1. Prometheus → Status → Targets.
2. `docker compose -f deploy/compose.yaml ps` and the container's logs.

### Fix
| Cause | Action |
|---|---|
| The process crashed | Restart it; read the last log lines for the panic or the configuration error. |
| The admin port is blocked | Restore the network path from Prometheus to `:8081`. |

### Escalate
If the service will not start, roll back to the previous image.

### After
Incident report if the service was down for customers.
