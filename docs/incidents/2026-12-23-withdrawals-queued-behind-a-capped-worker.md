# 2026-12-23: withdrawals queued behind a capped worker

Found in the chaos runs before release; no customer was affected. Blameless: it describes what the system allowed.

- Severity: SEV3 (degraded): withdrawals slow to settle, no money wrong
- Duration: three of ten 10-minute chaos runs on GitHub Actions, about 02:38 to 02:51 UTC
- Impact: up to 931 withdrawals per run still waiting for the bank five minutes after the load stopped; `wallet verify --simulator` reported the bank's payouts ahead of the wallet's settled withdrawals until they drained. Every entry balanced; no transfer was lost or duplicated.
- Personal data involved: no

## Timeline
| Time (UTC) | Event |
|---|---|
| 02:33 | Ten chaos runs start: 100 transfers, 10 withdrawals and 10 deposits a second, with kills and a lost bank |
| 02:43 | Load stops; the runs wait up to five minutes for jobs to drain |
| 02:50 | Detected by the checker in three runs: bank totals differ, 931 to 5,993 jobs still queued |
| 02:55 | Worker logs show jobs finishing at a flat 99.5 a second from start to end |

## Root cause
River fetches at most as many jobs as there are free workers, at most every 100 ms. A worker defaulted to 10, so it ran about 100 jobs a second whatever the load. Each transfer queues a `transfer.completed` job, so 100 transfers a second alone filled it, and withdrawal jobs waited behind them; a queue that only grows does not drain in five minutes.

## What went well, what did not
- The checker caught it as a bank difference, and every run kept its books balanced.
- Nothing alerted on a growing job queue: the job metrics count outcomes, not waiting jobs.
- The first fix, 50 workers, kept up but took CPU from the service (transfer p99 25 → 87 ms on four CPUs); measuring 10, 20, 30 and 50 found 20.

## Actions
| Action | Type (prevent, detect, mitigate) | Issue |
|---|---|---|
| Worker default raised to 20 jobs at once, documented with the fetch limit in `docs/configuration.md` | prevent | `perf(app): run 20 jobs at once in a worker by default` |
| Chaos runs wait up to 15 minutes for River's retries, and fail if a job is left | detect | `test: start chaos faults once k6 sends transfers, and wait out retries` |
| Alert on the age of the oldest available job | detect | open |
