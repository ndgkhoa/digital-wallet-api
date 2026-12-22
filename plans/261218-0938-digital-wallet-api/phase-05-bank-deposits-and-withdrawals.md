---
phase: 5
title: "Bank simulator, deposits and withdrawals"
status: completed
priority: P1
dependencies: [4]
---

# Phase 05: Bank simulator, deposits and withdrawals

## Overview
Money entering and leaving through an outside bank that behaves like a real one: slow, sometimes silent, sometimes calling back twice.

## Requirements
- `cmd/banksim`: HTTP API for payouts and status queries, signed callbacks (HMAC with timestamp), a daily settlement file (CSV), and fault settings per request: delay, timeout, error, duplicate callback, late callback, wrong amount.
- Deposits: a payment reference per user. The bank's callback credits the wallet once. Unknown references go to the suspense account for operators.
- Withdrawals: PIN, limits, move the amount from the wallet to `withdrawals_in_flight`, call the bank from a River worker (never inside a transaction), then settle or release.
- States: `pending` → `processing` → `succeeded` or `failed`. A timeout or 5xx keeps `processing` and schedules a status query with backoff. Only a definite answer moves it on.
- The callback endpoint checks signature and timestamp window, deduplicates by bank reference, accepts callbacks in any order, and confirms the result with a status query before money moves.
- Bank account numbers are encrypted in the app with a key ID, with the last four digits and an HMAC stored for display and lookup.
- Bank client: timeouts, retries only for safe calls, a circuit breaker, and our idempotency key on every outgoing request.

## Design (2026-12-21)
- Libraries: `sony/gobreaker` v2 for the breaker (most used maintained Go breaker; hystrix-go is inactive since 2024), `cenkalti/backoff` v5 for retries, Toxiproxy v2 for network faults.
- `internal/banksim` holds the simulator (in-memory payouts and deposits, HMAC-signed callbacks, daily CSV); `cmd/banksim` serves it. Faults ride on a request header so each test sets its own.
- `internal/bank` is the client adapter: per-attempt timeout, retry only with our idempotency key and never on 4xx, one breaker shared by payouts and status checks.
- `internal/funding` owns deposits and withdrawals. Postings: withdrawal request debits the wallet and credits `withdrawals_in_flight`; success moves in-flight to `bank_settlement`; failure returns it to the wallet. A confirmed deposit debits `bank_settlement` and credits the wallet, or `suspense` for an unknown reference.
- Bank account numbers: AES-256-GCM with a key ID, plus last four digits and an HMAC for lookup; keys from config like the PIN pepper.

## Implementation steps
1. Bank simulator with its own tests and fault switches. Done.
2. Bank client: breaker, retries for payouts only, single-try lookups, `wallet_bank_calls_total`. Done.
3. Deposit flow and suspense handling: per-wallet `DEP-` reference, signed callback inbox with dedup, `deposit.reported` job that confirms with the bank before posting, suspense for unmatched money, Bruno flow through banksim. Done.
4. Withdrawal flow through the in-flight accounts from phase 02; worker with `MaxAttempts` and `UniqueOpts`: `POST /v1/withdrawals` (PIN, idempotency key, shared `limits` package and `wallet_outgoing` view), `withdrawal.requested` job, account numbers sealed with AES-256-GCM bound to the reference. Done.
5. Status-check job for withdrawals stuck in `processing`: the same `Advance` asks by reference, resends under the same key when the bank never got it, snoozes 30 s while the bank processes; payout callbacks add `withdrawal.reported`. Done.
6. Toxiproxy between the app and the simulator; QC scenarios 8 to 11: latency and reset toxics in `TestAdvance_NetworkFaultsKeepTheWithdrawalProcessing`; QC 8–9 in the deposit tests and Bruno, QC 10 in `TestAdvance_UnknownOutcomeKeepsProcessingAndPaysOnce`, QC 11 in `TestAdvance_ReleasesTheMoneyWhenTheBankRefuses`. Done.

## Success criteria
- [x] No transaction is open during a bank call. `TestAdvance_HoldsNoTransactionWhileTheBankIsSlow` reads `pg_stat_activity` while the bank is delayed; it fails when the call is moved into a transaction.
- [x] Killing the worker at any point leaves every withdrawal recoverable and the ledger balanced. Each step is a separate commit (hold, marked sent, bank call, outcome), each is repeatable, and River runs a killed worker's job again after 2 minutes. Tests fail each step in turn (`TestAdvance_FailureMarkingItSentSendsNothing`, `TestAdvance_FailurePostingTheOutcomeIsRetried`, lost replies, network faults) and check one posting and a balanced ledger.

## Review (2026-12-22)
Checked against `docs/code-review-checklist.md`. Fixed: a refused payout status query released the held money while the bank might have paid; a boolean parameter that switched behaviour; no concurrent withdrawal test; undocumented file kinds and rollout order. Open: hot `withdrawals_in_flight` and `bank_settlement` rows, the callback endpoint's per-IP limit, and metrics for suspense and long `processing`.

## Follow-ups (2026-12-22)
- Hot accounts: `bank_settlement` and `withdrawals_in_flight` split into sixteen each, picked by wallet, as Modern Treasury does for its settlement account and as fee revenue already is. Concurrent withdrawals from 32 wallets: 2.1 ms to 1.3 ms each (`docs/benchmarks.md`).
- Bank callbacks have their own per-IP bucket (6,000 a minute) instead of the customers' 600, as OWASP's webhook guidance suggests: keep a limiter, separate from users, with the HMAC as the real gate.
- `wallet worker` exports suspense balance and unsettled withdrawal count and age, read at scrape with a 2 s timeout over a partial index. Alert rules stay in phase 08.
- `TestErrorCodes_EachMappedCodeIsDocumentedAndInTheContract` and `TestDomainErrors_EachHasARowOrIsInternal` keep the error table complete; three client errors that ended as 500 now answer `validation_failed`.

