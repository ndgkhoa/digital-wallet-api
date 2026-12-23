# 0005. Keep money in flight on accounts, not pending entries

- Status: accepted
- Date: 2026-12-18

## Context
A withdrawal waits for the bank, and a hold waits for capture. Until then the money must not be spendable, yet it has not left. Ledgers model this either with a status on the entry (pending, then posted or archived) or with separate accounts that hold the money in between.

## Options
| Option | For | Against |
|---|---|---|
| Pending entries with posted, pending and available balances | One entry per operation; common in ledger products | The entry's status changes, so journal rows are updated; three balances to keep right per account |
| In-flight and hold accounts; every step is a new posted entry | The journal stays append-only; one balance per account; each step is visible in the history | Two or three entries per operation |

## Decision
Entries are always final. A withdrawal moves money from the wallet to `withdrawals_in_flight`, then to `bank_settlement` when the bank confirms, or back to the wallet when it refuses. Holds use the `holds` account the same way.

## Consequences
- The app role has no `UPDATE` on journal tables, and triggers reject changes even from the schema owner.
- A wallet's available balance is its balance; limits add what sits in flight for that wallet, found by entry reference.
- Reports that need "pending" totals read the in-flight accounts.
