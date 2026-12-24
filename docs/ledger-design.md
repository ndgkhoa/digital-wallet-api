# Ledger design

Every movement of money is one balanced journal entry in Postgres. This page lists the accounts and the entry each money flow posts. The rules behind the amounts are in [business rules](business-rules.md); why a double-entry ledger at all is [ADR 0001](adr/0001-record-money-in-a-double-entry-ledger-in-postgres.md).

## Model

| Table | Holds | Changes |
|---|---|---|
| `ledger_accounts` | one row per account: type, currency, running `debits` and `credits`, a `version` | totals and version, only by a posting |
| `journal_entries` | one row per entry: `kind`, `reference`, unique together | never |
| `postings` | one row per account an entry touches: signed amount, `balance_after`, `account_version` | never |

- Amounts are whole dong in `bigint`; a posting is a debit (positive) or a credit (negative), and an entry's postings sum to zero per currency. A deferred trigger refuses an entry that does not balance or has fewer than two postings, at commit.
- `journal_entries` and `postings` are append-only: the app's role has no `UPDATE` or `DELETE`, and a trigger refuses both. A mistake is corrected by a new entry.
- Balance is signed in the account's normal direction: debits − credits for assets and expenses, credits − debits for liabilities and revenue. Only accounts with `allow_negative` may go below zero; a customer's wallet may not.
- Accounts are locked in ascending ID order in one statement before an entry posts, so two entries never wait on each other in a cycle.
- `(kind, reference)` is unique, so posting the same business event twice fails instead of moving money twice.
- `wallet verify` and an hourly job recompute every balance from the postings and check every entry balances; `wallet_ledger_inconsistencies` alerts if either finds anything.

## Chart of accounts

All in VND. "×16" means sixteen rows `<code>_00` to `<code>_15`; a posting picks one from a key, and the account's balance is the sum of the sixteen. One row would make every transfer, deposit or withdrawal wait on the same lock.

| Account | Type | Rows | Meaning |
|---|---|---|---|
| customer or merchant wallet | liability | one per wallet | money the wallet owes its owner |
| merchant receipt accounts | liability | 16 per merchant wallet | payments into a merchant, swept into its wallet before money leaves it |
| `bank_settlement` | asset | ×16, by wallet account | money held at the partner bank |
| `withdrawals_in_flight` | liability | ×16, by wallet account | withdrawals sent to the bank and not yet settled |
| `holds` | liability | ×16, by wallet account | money approved for a merchant and not yet captured or returned |
| `fee_revenue` | revenue | ×16, by sender account | transfer fees earned |
| `suspense` | liability | 1 | money received that matches no wallet, until someone places it |
| `reconciliation_adjustments` | expense | 1 | approved corrections that are no one's money, such as a bank fee |
| `deposits_in_flight` | asset | 1 | created with the ledger; no flow posts to it today |

System accounts allow a negative balance: `bank_settlement` starts at zero and goes up, and corrections may move either way.

## Money flows

Each table is one entry or a choice of entries; each row is one posting, its amount in the debit or the credit column.

### Transfer (`transfer`, reference `TRF-…`)
| Entry | Account | Debit | Credit |
|---|---|---|---|
| `transfer` | sender wallet | amount + fee | |
| | recipient wallet, or a merchant's receipt account | | amount |
| | `fee_revenue_NN`, only when the fee is not zero | | fee |

The sender's balance and limits are checked after the lock, in the same transaction.

### Deposit (`deposit`, reference = the bank's transaction ID)
| Entry | Account | Debit | Credit |
|---|---|---|---|
| `deposit` | `bank_settlement_NN` | amount | |
| | wallet whose deposit reference matched, or `suspense` | | amount |

Posted by the worker after the bank confirms the transaction; a second callback for the same bank ID finds the entry already posted.

### Withdrawal (reference `WDR-…`)
The hold posts when the customer asks; then, on a definite answer from the bank, one of the other two.

| Entry | Account | Debit | Credit |
|---|---|---|---|
| `withdrawal` | wallet | amount | |
| | `withdrawals_in_flight_NN` | | amount |
| `withdrawal_settled` | `withdrawals_in_flight_NN` | amount | |
| | `bank_settlement_NN` | | amount |
| `withdrawal_released` | `withdrawals_in_flight_NN` | amount | |
| | wallet | | amount |

A timeout or lost reply posts nothing; the worker asks the bank again.

### Payment hold (gRPC `PaymentService`; reference: the payment's `PAY-…` for the approval, the operation's ID after it)
| Entry | Account | Debit | Credit |
|---|---|---|---|
| `hold_authorized` | wallet | amount | |
| | `holds_NN` | | amount |
| `hold_captured` | `holds_NN` | amount | |
| | merchant receipt account | | amount |
| `hold_released`, `hold_expired` | `holds_NN` | rest held | |
| | wallet | | rest held |
| `receipts_swept`, before a refund | each receipt account holding money | its balance | |
| | merchant wallet | | their total |
| `hold_refunded` | merchant wallet | amount | |
| | customer wallet | | amount |

The sweep and the refund post in the same transaction.

### Settlement correction (`settlement_adjustment`, reference = the break's ID)
Posted only after a second operator approves it.

| Case | Account | Debit | Credit |
|---|---|---|---|
| bank has more than we booked | `bank_settlement_00` | difference | |
| | `suspense` or `reconciliation_adjustments` | | difference |
| bank has less | `suspense` or `reconciliation_adjustments` | difference | |
| | `bank_settlement_00` | | difference |

### Local seed (`seed_deposit`)
`make seed` gives sample wallets money with `D bank_settlement_NN, C wallet`, without the bank simulator. This is why `wallet verify --simulator` compares the bank with the `deposits` and `withdrawals` tables, not with `bank_settlement`.

## Invariants

`wallet verify` (and `--simulator` against the bank simulator) checks:

1. Every account's `debits` and `credits` equal the sum of its postings, its version equals their count, and its latest `balance_after` equals its balance.
2. Every entry balances to zero per currency.
3. Every idempotency key for a transfer or withdrawal names one that exists, and every one has its key.
4. With `--simulator`: the bank received what `deposits` booked and paid out what settled withdrawals booked, and no withdrawal still waits for the bank.
