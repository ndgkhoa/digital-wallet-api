---
phase: 4
title: "Transfers"
status: in-progress
priority: P1
dependencies: [2, 3]
---

# Phase 04: Transfers

## Overview
Wallet-to-wallet transfers with fees, limits and idempotency. This is the main money path; sections 2 and 3 of the review checklist apply in full.

## Requirements
- `POST /v1/transfers` with `Idempotency-Key`; recipient by phone or wallet ID; amount; note; PIN header.
- Idempotency records per user: key, request hash, status, locked-until, result ID or error code. The key is claimed in its own short transaction: a second request while the first runs gets 409 `idempotency_key_in_progress`; the same key with a different hash gets 422 `idempotency_key_reused`. The result is stored in the transfer's transaction. A claim left by a crash expires and can be taken over.
- Fee rules in configuration (flat, or percentage in basis points with minimum and maximum, rounded half up to a whole đồng). The fee is posted to fee revenue in the same journal entry.
- Limits are checked inside the transaction, after the locks, counting completed transfers and the money still on hold or in flight.
- A transfer ends `completed` or `rejected` synchronously; every attempt is recorded.
- Event `transfer.completed` inserted with River `InsertTx` for webhooks and notifications.
- `GET /v1/transfers` (cursor), `GET /v1/transfers/{id}`, `GET /v1/wallets/me/statement` with running balance.

## Carried over
- `wallet worker`, the River client, and River's schema added as goose migrations with grants for `wallet_app`.

## Decisions
- PIN check moved from argon2id to a keyed HMAC-SHA256: argon2 took ~25 ms a check and capped the service near 40 PIN checks a second, far from 200 transfers a second; for six digits the secret key, not hash cost, is what resists an offline attack (OWASP Password Storage Cheat Sheet). Measured by a parallel benchmark, 2026-12-21.

## Implementation steps
1. Schema and queries for transfers and idempotency records.
2. Service: validate, claim the key, begin, lock, check limits, post, record, enqueue, complete the key, commit. A replay loads the stored result or error.
3. HTTP adapter and problem codes; Bruno folder covering QC scenarios 1 to 7.
4. Tests: retry storm with one key, 200 concurrent spends, two-way transfers looking for deadlocks, limit edges around midnight and month end in business time, overflowing amounts, a crash between claim and commit.

## Progress (2026-12-21)
- Done: schema for transfers and idempotency keys; idempotency with leases; fees in basis points; limits per transfer, business day and month; transfer service; API (send, list, get, statement); Bruno flow; River schema, `transfer.completed` with `InsertTx`, `wallet worker`; seed with balances and PINs; k6 test and `load` workflow.
- Changed on the way: PIN check moved to a keyed HMAC (argon2 capped checks near 40 a second) and runs under the row lock; fee revenue split into 16 accounts after load tests showed lock queues; Postgres tuned in compose.
- Bruno covers QC 1, 2, 3, 4 and the per-transfer limit; QC 5 (200 concurrent), 6 (two-way, no deadlock) and 7 (daily and monthly limits at local midnight and month end) are Go integration tests, as Bruno cannot send in parallel.
- Load on a Mac (`docs/benchmarks.md`): p50 2.4 ms, p95 23 ms, p99 947 ms, 0 errors; the tail comes from Docker Desktop disk stalls. Linux runner result pending.

## Success criteria
- [x] QC scenarios 1 to 7 pass, end to end or as integration tests.
- [ ] p99 under 50 ms at 200 transfers per second, recorded in the pull request: 42 ms on a fresh stack for one minute; not yet over 10 minutes.
