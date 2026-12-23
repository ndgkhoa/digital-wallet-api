# 0001. Record money in a double-entry ledger in Postgres

- Status: accepted
- Date: 2026-12-18

## Context
A wallet balance that is a number updated in place cannot explain itself: after a bug or a crash nobody can say where money went. Wallets, fees, holds and the bank's settlement account must always add up, and every movement must be traceable.

## Options
| Option | For | Against |
|---|---|---|
| Balance column updated in place | Simple, fast | No history; a bug silently creates or loses money |
| Double-entry journal in Postgres | Every entry sums to zero; history is the source of truth; checked by constraints in one transaction | More tables and care with locking |
| Dedicated ledger product (TigerBeetle, a SaaS ledger) | Built for throughput | Another system to run and keep consistent with ours |

## Decision
Every movement is a journal entry of postings that sum to zero per currency, stored append-only in Postgres. Balances are derived from postings, kept in step inside the same transaction.

## Consequences
- Corrections are reversing entries; the app role cannot update or delete journal rows.
- Hot accounts (fee revenue, a busy merchant) need batching or sub-accounts if they become a bottleneck. Fee revenue became sixteen sub-accounts once load tests showed transfers queuing on its row lock; credit-only accounts split safely, because no overdraft check needs one row.
- `ledger.Verify` can prove at any time that the books balance.
