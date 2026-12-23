# Benchmarks

Load-test results, with the hardware they ran on. How to run them: `make load-up` then `make load`, or the `load` workflow on GitHub Actions. Targets are in [service level objectives](service-level-objectives.md).

## Transfers: POST /v1/transfers at 200 a second, 10 minutes

1,000 seeded customers send 1,000 VND to random others; fee 0.5% (min 1,000, max 10,000 VND); River worker running.

| Date | Where | Change | Transfers | Errors | p50 | p95 | p99 | max |
|---|---|---|---|---|---|---|---|---|
| 2026-12-21 | Apple M4, 16 GB, Docker Desktop | fee revenue split into 16 accounts | 119,678 | 0 | 4.2 ms | 125 ms | 1.12 s | 2.76 s |
| 2026-12-21 | Apple M4, 16 GB, Docker Desktop | plus Postgres tuned in compose | 119,567 | 0 | 2.4 ms | 23 ms | 947 ms | 3.8 s |
| 2026-12-21 | GitHub Actions ubuntu-latest (4 vCPU, 16 GB), Docker | same code | 120,001 | 0 | 7.3 ms | 11 ms | 17 ms | 555 ms |
| 2026-12-21 | GitHub Actions ubuntu-latest (4 vCPU, 16 GB), Docker | PIN peppered, then argon2id at 8 MiB | 120,001 | 0 | 9.0 ms | 20 ms | 38 ms | 363 ms |
| 2026-12-22 | GitHub Actions ubuntu-latest (4 vCPU, 16 GB), Docker | `develop` before deposits and withdrawals, run beside the next row | 120,000 | 0 | 9.1 ms | 23 ms | 45 ms | 393 ms |
| 2026-12-22 | GitHub Actions ubuntu-latest (4 vCPU, 16 GB), Docker | deposits, withdrawals; limits read `wallet_outgoing` | 120,001 | 0 | 8.9 ms | 20 ms | 34 ms | 343 ms |

### What limited it
- Before the split, every transfer locked the one `fee_revenue` row until commit; lock waits dominated the slow-statement log. The split cut them about fifteenfold.
- After it, slow commits dominate, rising during checkpoints. Docker Desktop's virtual disk on macOS stalls fsync far more than Linux; the Linux runner, with the same code, meets the 300 ms objective at 17 ms p99 and is the reference.

### Shared runners vary
On 2026-12-22 the same `develop` commit ran at 9.1 ms p50 in one run and 2.6 s in two others, with runners started at the same time as the pull request's. Compare a change only against a run of its base made beside it, and repeat a run that misses the objective before reading anything into it.

### 2026-12-23: the check moves to 100 a second
With the worker raised to 20 jobs at once (10 capped it near 100 jobs a second, so its queue grew without end at 200 transfers a second), runners topped out at about 170 transfers a second and missed the objective at 200 on every CPU they landed on. The `load` workflow now judges at 100 and prints the runner's CPU; runs at 200 are on demand (`rate=200`).

| Date | Runner CPU (4 vCPU, 16 GB) | Rate | Transfers | Dropped | p50 | p95 | p99 | max |
|---|---|---|---|---|---|---|---|---|
| 2026-12-23 | Intel Xeon Platinum 8573C | 100 | 60,001 | 0 | 15 ms | 23 ms | 73 ms | 504 ms |
| 2026-12-23 | Intel Xeon Platinum 8573C | 200 | 111,736 | 8,264 | 2.62 s | 2.82 s | 3.04 s | 3.38 s |

## Hot account: everyone pays one merchant
`test/load/hot-account.js`: 1,000 customers pay the sample merchant 1,000 VND each at RATE a second. Its wallet has sixteen receipt accounts; a transfer credits the one its ID picks, and a refund sweeps them back first ([business rules](business-rules.md)).

| Date | Where | Recipient | Rate | Transfers | Dropped | p50 | p95 | p99 |
|---|---|---|---|---|---|---|---|---|
| 2026-12-23 | GitHub Actions, CPU not recorded | one customer wallet, one row | 200 | about 120,000 | | | | 4.48 s |
| 2026-12-23 | Apple M4, Docker Desktop, run back to back | one customer wallet, one row | 200 | 12,000 | | | | 34 ms |
| 2026-12-23 | Apple M4, Docker Desktop, run back to back | merchant, sixteen receipt accounts | 200 | 12,000 | | 6.5 ms | 8.6 ms | 19 ms |
| 2026-12-23 | GitHub Actions, AMD EPYC 7763 | merchant, sixteen receipt accounts | 100 | 60,001 | 0 | 16 ms | 24 ms | 36 ms |
| 2026-12-23 | GitHub Actions, AMD EPYC 7763 | merchant, sixteen receipt accounts | 200 | 107,500 | 12,501 | 2.69 s | 3.01 s | 3.15 s |

At 100 a second paying one merchant costs no more than paying random customers (36 ms against 73 ms p99 on the rows above). At 200 the runner runs out of CPU whoever is paid: one hot-account run of the same commit passed at 284 ms p99, the next missed at 3.4 s.

## Spike and funding
| Date | Scenario | Runner CPU | Load | Result |
|---|---|---|---|---|
| 2026-12-23 | `spike.js` | AMD EPYC 9V45 | 100 a second, 300 for a minute, back to 100 | 43,927 transfers, 0 failed; 4,072 dropped at the peak; p99 26.8 ms from 30 s after the spike |
| 2026-12-23 | `funding.js` | AMD EPYC 7763 | 20 withdrawals and 20 deposits a second, callbacks twice and 2 s late | 12,001 withdrawals, p99 22.8 ms, 0 failed; checker and bank totals match after |

A spike's users must stay under 30 transfers a minute each (`transfer-user` rate limit): at a peak of P a second, seed at least 2 × P customers.

## Chaos: `make chaos`, ten minutes each
Transfers at 100 a second with withdrawals and deposits at 10 each, while the service and the worker are killed with SIGKILL, Postgres restarts and the bank is cut off for 20 s, every 15 to 35 s; then the jobs drain and `wallet verify --simulator` runs, and every acknowledged transfer is looked up.

| Date | Runs | Faults injected | Acknowledged transfers | Missing | Duplicated | Invariant violations |
|---|---|---|---|---|---|---|
| 2026-12-23 | 10 side by side, GitHub Actions | 160 | 577,529 | 0 | 0 | 0 |

Earlier runs on the way failed for reasons in the test, not the wallet, and each led to a change: faults began before k6 had logged in; the drain gave up before River's fifth attempt (about ten minutes after the fourth); ten workers could not keep up with 100 transfers and 20 funding jobs a second; and the simulator called back once, so a deposit whose callback hit a restarting service was never heard of until it retried.

## Withdrawals: BenchmarkWithdraw_ManyWallets
Concurrent withdrawals from 32 wallets (`go test -bench BenchmarkWithdraw_ManyWallets -benchtime 3000x -count 3 -cpu 8 ./internal/funding/`), Apple M4, Postgres in Testcontainers.

| Date | Change | Time per withdrawal, 3 runs |
|---|---|---|
| 2026-12-22 | one `withdrawals_in_flight` and one `bank_settlement` row | 2.12, 2.12, 2.17 ms |
| 2026-12-22 | sixteen of each, picked by wallet | 1.26, 1.32, 1.43 ms |

Every hold locked the single in-flight row; sixteen let holds from different wallets commit side by side.

