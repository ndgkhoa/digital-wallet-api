---
phase: 2
title: "Ledger core"
status: completed
priority: P1
dependencies: [1]
---

# Phase 02: Ledger core

## Overview
The append-only double-entry ledger that every later phase posts through. No customer HTTP yet; only read-only admin views.

## Requirements
- Tables: `ledger_accounts` (type asset, liability, revenue or expense; currency; may-go-negative flag; debit and credit totals; version), `journal_entries` (kind, reference unique per kind, created_at), `postings` (entry, account, signed amount, currency).
- System accounts created by migration: bank settlement, fee revenue, deposits in flight, withdrawals in flight, holds, suspense.
- `money` package: `Amount`, add and subtract with overflow and currency checks, parsing and formatting of minor units.
- `ledger.Post(ctx, tx, entry)`: checks the entry balances per currency, locks accounts in ascending ID order, checks the available balance of accounts that may not go negative, inserts postings, updates balances.
- Balances: one balance per account in its normal direction. Money that is not final yet sits on in-flight and hold accounts, see [ADR 0005](../../docs/adr/0005-keep-money-in-flight-on-accounts-not-pending-entries.md).
- Database guards: the app role has no `UPDATE` or `DELETE` on `journal_entries` and `postings`; a deferred constraint trigger checks that each entry sums to zero; `check` constraints on signs and currency.
- `ledger.Verify(ctx)` recomputes every balance from postings and compares, in one snapshot. Tests use it now; the reconcile job and its metric use it in phase 07.

## Carried over
- sqlc configuration with `sqlc vet` and `sqlc diff` in the `lint-sql` gate.
- depguard rule: `<domain>/store` is imported only by `repository.go`.

## Changed during the build
- No `account_balances` table and no pending entries: see ADR 0005. The balance lives on `ledger_accounts`, so a `CHECK` rejects a negative wallet and the app role may update only the balance columns.
- The admin read API (account, balance, postings with cursor pagination) moves to phase 03, which brings authentication and staff roles. An unauthenticated money view is not shipped.
- Migrations have no Down section: they are forward-only, as `docs/code-standards.md` says.
- An owner of a wallet is not stored on the ledger account; phase 03's wallet table points to its ledger account.

## Implementation steps
1. Schema migrations, squawk clean.
2. sqlc queries and the generated store.
3. `money` with unit and property tests.
4. `Post` with integration tests, plus a rapid property test: random valid and invalid entries, after which `Verify` holds and rejected entries changed nothing.
5. Concurrency test: 500 goroutines posting to overlapping accounts; no deadlock reaches the caller; `Verify` holds.
6. Admin read API: account, balance, postings, with cursor pagination.

## Success criteria
- [x] A test proves the database rejects any change to a posted entry: `TestSchema_PostedEntriesCannotChange`.
- [x] Property and concurrency tests pass with `-race` over 100 runs.
- [x] Hot-account benchmark recorded as the baseline for phase 09.

## Baseline
`BenchmarkService_Post_HotFeeAccount`, 10 parallel workers, every entry credits the fee account: 756 µs per entry, about 1,300 entries per second. Apple M4, Postgres 18 in Docker, 2026-12-18.

## Risks
- Fee and settlement accounts are hot. Measure first; if needed, stop locking system accounts that may go negative and update their balances in batches.
