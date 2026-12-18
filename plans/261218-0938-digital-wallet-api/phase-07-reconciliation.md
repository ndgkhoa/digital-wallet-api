---
phase: 7
title: "Reconciliation"
status: pending
priority: P2
dependencies: [5]
---

# Phase 07: Reconciliation

## Overview
Every day, prove that our books match the bank's, and give operators a list of differences to resolve.

## Requirements
- Import the bank's settlement file, from the simulator or uploaded by an operator. Parse strictly and keep the raw lines.
- Matching in tiers: exact on bank reference and amount; then reference only (amount break); then amount within a date window (reference break). Anything left on either side is a break.
- Break types: missing at bank, missing in ledger, amount differs, duplicate, timing (settles the next day).
- Operator API: list breaks, assign, resolve with a reason. A resolution that moves money posts an adjusting entry approved by a second operator.
- `wallet reconcile --date` command and a daily River job. Metrics for open breaks and their age; an alert when a break is older than a day.
- `ledger.Verify` runs inside the daily job and sets `wallet_ledger_inconsistencies` to the number of accounts and entries it lists.

## Implementation steps
1. File parser with a fuzz test.
2. Matching as pure functions with table and property tests.
3. Storage, job, operator endpoints, audit records.
4. QC scenario 16, and a 100,000-line file processed within one minute.

## Success criteria
- [ ] Running reconciliation twice for the same day gives the same breaks.
- [ ] Every break type is produced by an end-to-end test through the simulator's fault settings.
