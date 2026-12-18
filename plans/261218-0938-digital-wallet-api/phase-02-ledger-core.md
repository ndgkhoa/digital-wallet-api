---
phase: 2
title: "Ledger core"
status: pending
priority: P1
dependencies: [1]
---

# Phase 02: Ledger core

## Overview
The append-only double-entry ledger that every later phase posts through. No customer HTTP yet; only read-only admin views.

## Requirements
- Tables: `ledger_accounts` (type asset, liability, revenue or expense; normal side; currency; owner; may-go-negative flag), `journal_entries` (kind, reference, created_at), `postings` (entry, account, signed amount, currency), `account_balances` (posted and pending debits and credits, version).
- System accounts created by migration: bank settlement, fee revenue, deposits in flight, withdrawals in flight, holds, suspense.
- `money` package: `Amount`, add and subtract with overflow and currency checks, parsing and formatting of minor units.
- `ledger.Post(ctx, tx, entry)`: checks the entry balances per currency, locks accounts in ascending ID order, checks the available balance of accounts that may not go negative, inserts postings, updates balances.
- Balances: posted, pending and available, following [Modern Treasury's definitions](https://moderntreasury.com/journal/how-to-scale-a-ledger-part-ii).
- Database guards: the app role has no `UPDATE` or `DELETE` on `journal_entries` and `postings`; a deferred constraint trigger checks that each entry sums to zero; `check` constraints on signs and currency.
- `ledger.Verify(ctx)` recomputes every balance from postings and compares. Tests, the reconcile job and a metric use it.

## Carried over
- sqlc configuration with `sqlc vet` and `sqlc diff` in the `lint-sql` gate.
- depguard rule: `<domain>/store` is imported only by `repository.go`.

## Implementation steps
1. Schema migrations, squawk clean.
2. sqlc queries and the generated store.
3. `money` with unit and property tests.
4. `Post` with integration tests, plus a rapid property test: random valid and invalid entries, after which `Verify` holds and rejected entries changed nothing.
5. Concurrency test: 500 goroutines posting to overlapping accounts; no deadlock reaches the caller; `Verify` holds.
6. Admin read API: account, balance, postings, with cursor pagination.

## Success criteria
- [ ] A test proves the database rejects any change to a posted entry.
- [ ] Property and concurrency tests pass with `-race` over 100 runs.
- [ ] Hot-account benchmark (posts per second hitting the fee account) recorded as the baseline for phase 09.

## Risks
- Fee and settlement accounts are hot. Measure first; if needed, stop locking system accounts that may go negative and update their balances in batches.
