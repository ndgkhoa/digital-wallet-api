# 0007. Spread hot accounts over sixteen rows

- Status: accepted
- Date: 2026-12-23

## Context
Every posting locks the rows of the accounts it touches until commit. Accounts that most entries share (fee revenue, bank settlement, money in flight, holds) and a merchant paid by many customers at once made entries wait in line: with one `fee_revenue` row, lock waits dominated the slow log, and with one merchant row the hot-account load test reached 4.48 s p99 at 200 transfers a second.

## Options
| Option | For | Against |
|---|---|---|
| One row, shorter transactions (lock the hot account last) | No schema change | Breaks the rule that accounts are locked in ID order, so entries can deadlock; still one row |
| Buffer postings and apply them in batches | Highest throughput | Balances lag; a second write path to keep correct |
| Several rows for one logical account, picked by a key; sum them to read | Locks spread at once; each posting stays a normal entry | Reports sum rows; money paid into many rows must be gathered before it is spent |

## Decision
Sixteen rows: `fee_revenue`, `bank_settlement`, `withdrawals_in_flight` and `holds` as `_00` to `_15`, picked from the wallet's or sender's account; and sixteen receipt accounts per merchant wallet, picked from the payment's ID. Before money leaves a merchant, the same transaction locks its wallet and all its receipt accounts with the rest, in ID order, and sweeps them into the wallet.

## Consequences
- Lock waits on these rows fell about fifteenfold for fees; paying one merchant costs no more than paying random customers at 100 a second (docs/benchmarks.md).
- A balance of a sharded account, or of a merchant, is a sum; the ledger design lists which.
- A single customer wallet that receives many payments still queues on its row; it is not sharded.
