---
phase: 9
title: "Proof: load, faults and invariants"
status: pending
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
- [ ] `docs/benchmarks.md` has the results table (throughput, p50, p99, errors) and how to reproduce it.
- [ ] Ten chaos runs of ten minutes: zero invariant violations, zero lost or duplicated acknowledged transfers.
