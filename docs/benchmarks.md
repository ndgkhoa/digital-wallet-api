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

## Withdrawals: BenchmarkWithdraw_ManyWallets
Concurrent withdrawals from 32 wallets (`go test -bench BenchmarkWithdraw_ManyWallets -benchtime 3000x -count 3 -cpu 8 ./internal/funding/`), Apple M4, Postgres in Testcontainers.

| Date | Change | Time per withdrawal, 3 runs |
|---|---|---|
| 2026-12-22 | one `withdrawals_in_flight` and one `bank_settlement` row | 2.12, 2.12, 2.17 ms |
| 2026-12-22 | sixteen of each, picked by wallet | 1.26, 1.32, 1.43 ms |

Every hold locked the single in-flight row; sixteen let holds from different wallets commit side by side.

