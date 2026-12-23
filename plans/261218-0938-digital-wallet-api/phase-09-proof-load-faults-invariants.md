---
phase: 9
title: "Proof: load, faults and invariants"
status: in-progress
priority: P1
dependencies: [5, 6, 7]
---

# Phase 09: Proof: load, faults and invariants

## Overview
Show with numbers that the wallet stays correct under pressure. This becomes the headline of the README.

## Requirements
- Invariant checker `wallet admin verify`: the ledger balances, balances match postings, idempotency records match transfers, and the bank simulator's totals match our settlement accounts.
- k6 scenarios with thresholds as code, taken from `docs/service-level-objectives.md`: steady transfers, a spike, many users paying one merchant (hot account), deposits and withdrawals with bank faults.
- Chaos tests: SIGKILL the app and the worker at random during load, restart Postgres, cut the bank off with Toxiproxy. After each run the checker passes and every acknowledged transfer exists exactly once.
- Hot-account improvement if the phase 02 baseline is too low, measured before and after.
- Nightly workflow for fault tests and fuzzing, with results kept as artifacts.

## Baseline from phase 02
About 1,300 entries per second when every entry credits the fee account. Compare against it before changing how hot accounts are updated.

## Success criteria
- [x] `docs/benchmarks.md` has the results table (throughput, p50, p99, errors) and how to reproduce it.
- [x] Ten chaos runs of ten minutes: zero invariant violations, zero lost or duplicated acknowledged transfers.

## Decisions
- The checker stays `wallet verify` (it already existed for restores) instead of a new `wallet admin verify`; `--simulator` adds the bank's totals.
- Bank totals compare the simulator with the `deposits` and `withdrawals` tables, not the settlement accounts: seed money reaches wallets without going through the bank.
- The simulator retries a callback until a 2xx, for about 15 s, as banks and payment providers do; a wallet that restarts mid-callback still hears about the deposit.
- Hot account (user's choice, 2026-12-23): each merchant wallet gets sixteen receipt accounts; transfers and captures credit one, picked by the payment's ID; a refund sweeps them into the wallet's own account in the same transaction, all locked in ID order. Rejected: locking the recipient last (breaks the lock-order rule, risks deadlocks).
- A worker runs 20 jobs at once by default: River fetches at most the free workers every 100 ms, so 10 capped it near 100 jobs a second; 50 kept up but took CPU from the service (p99 25 → 87 ms with four CPUs).
- CI judges load at 100 transfers a second (user's choice, 2026-12-23): shared 4-vCPU runners top out near 170 a second, and the same commit at 200 ranged from 52 ms to 3 s p99. 200 is on demand.
- Spike judged by zero failures and p99 within the objective from 30 s after the spike (user's choice, 2026-12-23).

## Progress
- [x] `wallet verify` checks idempotency records and, with `--simulator`, the bank's totals
- [x] k6 scenarios: transfers, spike, hot-account, funding; `make load LOAD_SCENARIO=…`; load workflow picks the scenario and runs the checker after
- [x] `make chaos`: Toxiproxy overlay, SIGKILL of service and worker, Postgres restart, bank cut; checker and acknowledged transfers after
- [x] nightly workflow: one chaos run and ten minutes of each fuzz target; ten chaos runs on a pull request labelled `chaos`
- [x] merchant receipt accounts
- [x] CI numbers in `docs/benchmarks.md`, before and after for the hot account
- [x] ten chaos runs green: 577,529 acknowledged transfers, 160 faults, 0 lost, 0 duplicated, 0 violations
- [x] code review, PR body
