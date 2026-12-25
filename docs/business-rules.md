# Business rules

Rules about time and money that every domain applies the same way. Values marked *config* are set by environment variables and validated at start-up.

## Business time
- The business time zone is `Asia/Ho_Chi_Minh` (UTC+7, no daylight saving), *config* `WALLET_BUSINESS_TIMEZONE`. The binary embeds `time/tzdata`, so the image needs no system zone files.
- The database stores `timestamptz`; the API returns RFC 3339 in UTC. Only business rules convert to local time.
- A business day runs from 00:00:00 to 23:59:59.999999 local time; a business month is the calendar month in local time. `clock.Calendar` gives `Day(t)` and `Month(t)` as half-open UTC periods; no other code converts zones.
- Daily and monthly limits sum the transfers, the withdrawals and the payments still held whose `created_at` (a hold's `authorized_at`) falls in the current business day or month.
- Reconciliation uses the settlement date written in the bank's file, not the import time. A posting made after the bank's cut-off can match the next day's file; that is a `timing` break until it does.
- Tests cover 23:59:59 and 00:00:00 local time, the last day of a month, and 31 December.

## Amounts
- Amounts are integers in the minor unit of the currency (ISO 4217 exponent). VND has exponent 0, so the minor unit is one dong. Only VND is enabled.
- No value with a fraction is ever stored or returned. Rates are integers in basis points (1 bp = 0.01%).
- Every operation that can overflow `int64` returns `money.ErrOverflow`. The largest single amount accepted is *config* `WALLET_MAX_AMOUNT`, far below the `int64` limit.

## Fees
- Transfers carry a fee: flat, or a percentage in basis points with a minimum and a maximum, *config* `WALLET_TRANSFER_FEE_*`. Withdrawals and merchant payments carry none.
- Percentage fee = `amount × bps / 10_000`, rounded half up to a whole dong, then clamped to the minimum and maximum. Example: 33,333 VND at 50 bp is 166.665 VND, so the fee is 167 VND.
- `POST /v1/transfers/quote` shows the recipient's name, the fee and the total before the customer enters their PIN; it moves nothing and leaves the balance and the daily and monthly limits to the transfer itself. The fee is posted in the same journal entry as the transfer, to one of sixteen fee revenue accounts (`fee_revenue_00` to `fee_revenue_15`), picked from the sender's account. Fee revenue is their sum. One account made every transfer wait on the same row lock; see `docs/benchmarks.md`.
- For the same reason `bank_settlement` and `withdrawals_in_flight` are sixteen accounts each (`_00` to `_15`), picked from the wallet's account, so a withdrawal's hold and its settlement use the same one. A deposit that matches no wallet uses `_00`. Each balance is the sum of its sixteen.
- A merchant's wallet has sixteen receipt accounts besides its own (`wallet_receipt_accounts`), opened with the wallet. A capture or a transfer to the merchant credits one of them, picked from the payment's ID, so payments from many customers do not wait on one row. The merchant's balance is its own account plus its receipt accounts. Before money leaves (a refund), the same transaction locks all seventeen with the other accounts, in ID order, and moves what the receipt accounts hold into the merchant's own account as a `receipts_swept` entry. A merchant with money in any of them cannot close.

## Limits
- Per transaction, per business day and per business month, *config* `WALLET_LIMIT_*`, one set for every wallet; tiers by verification level would come with identity verification, which the service does not do. The default monthly limit is 100,000,000 VND, the cap in Article 26(1) of Circular 40/2024/TT-NHNN (as consolidated in 76/VBHN-NHNN). That cap counts transfers and payments, not a withdrawal to the holder's own account at the linked bank; this service counts every withdrawal, because it pays to any account number. Confirm against the circular in force before a release.
- Limits count completed operations and pending ones (withdrawals in `processing`, active holds). A released or failed operation stops counting.
- Limits are checked inside the transaction, after the accounts are locked.

## Frozen wallets
- An operator or admin freezes an active wallet with a reason, for fraud, a dispute or an authority's request, and lifts the freeze the same way; both are audited. A closed wallet can be neither.
- A frozen wallet sends and receives no transfer, makes no withdrawal and approves no payment (`wallet_frozen`); a deposit for it goes to `suspense`. A refund still reaches it. Its owner cannot close it until the freeze is lifted.
- The status is read after the ledger accounts are locked, so an operation either finished before the freeze or sees it.

## Deposits
- Each wallet has one deposit reference, `DEP-` plus 10 base32 characters, made the first time the customer asks for it. The customer writes it in the description of a bank transfer. Banks pass that text on changed, so the reference is found in it in any case, with the dash kept, dropped or turned into a space, among other words. Text with no reference, or with two different ones, sends the money to `suspense`; the deposit keeps the first 64 characters of what the payer wrote.
- A bank callback is only a hint. Money moves after the bank's own record, read with a status query, shows a received deposit; the amount credited is the bank's amount, not the callback's.
- A deposit is posted once per bank transaction ID: debit `bank_settlement`, credit the wallet. With no reference, an unknown one, or a wallet that is not active or not in the deposit's currency, the credit goes to `suspense` for operators instead.

## Withdrawals
- A withdrawal needs the PIN and an idempotency key, and counts against the same per transaction, daily and monthly limits as transfers. It moves the amount from the wallet to `withdrawals_in_flight` at once, so the balance shows what can still be spent.
- States: `pending` (held, not sent) → `processing` (may be at the bank) → `succeeded` or `failed`; `pending` may also end directly when the bank answers the first call. The database refuses any other move.
- A timeout, a 5xx or an open circuit breaker is no answer: the withdrawal stays `processing` and the job asks again with backoff, by reference first, then sends again under the same idempotency key, so the bank pays once.
- `succeeded` moves the money from `withdrawals_in_flight` to `bank_settlement`; `failed` returns it to the wallet with the bank's reason, or `bank_rejected` when the bank refused the request itself.
- A withdrawal that failed stops counting against the limits.

## Holds and refunds
- A merchant asks for an amount with `CreatePayment`; nothing moves and the merchant names no wallet. It shows the payment's ID to the customer as a QR code or a link, as wallet checkouts do.
- The customer sees the payment, with the merchant's name, at `GET /v1/payments/{id}` and approves it with their PIN at `POST /v1/payments/{id}/approve`, within 15 minutes (`hold.ApprovalWindow`); later the expiry job marks it `expired`. Any customer with the ID may see a payment nobody approved; once approved only the payer sees it, and anyone else gets `not_found`.
- Approval moves the amount from the payer's wallet to a `holds` account (sixteen, picked by the wallet), after the same checks as a transfer, and counts against the payer's limits until released. A payment is approved once.
- `CapturePayment` moves part or all of what is still held to the merchant's wallet (a receipt account), and may be called again until nothing is held or `expires_at` passes; after that it is refused (`invalid_state`) even before the expiry job runs. `ReleasePayment`, or the expiry job after `expires_at` (seven days from approval by default and at most), returns the rest to the customer.
- `RefundPayment` moves captured money from the merchant back to the customer, in parts if needed, never more than was captured in total. A refund to a customer who has closed their account is refused (`invalid_state`); a frozen wallet still gets its money back.
- Statuses: `pending` until approved, then `authorized` while anything is held, then `captured` (all of it captured), `released` or `expired` (the rest returned); `pending` may also end `expired` with nothing held. The database refuses any other move and a second payer.

## Reconciliation
- The bank sends one settlement file per business date, rows of `settled_on,bank_id,type,reference,amount,currency`. A file is imported only after its day ends, from the bank or by an operator with `wallet reconcile --date D --file F`, and is refused whole at its first bad row. The same bytes again are a no-op; other bytes for an imported date are refused.
- Our side of a date is every deposit and every succeeded withdrawal, dated by when the ledger booked it.
- Matching goes from strict to loose, as bank reconciliation tools do: the bank's ID and the amount; the bank's ID alone, an `amount_differs` break; then direction and amount within one day, the same day first, a `reference_differs` break. A bank ID listed again is a `duplicate`, a row no record explains is `missing_in_ledger`.
- A record the files do not show waits as `timing` until the next day's file is in, then turns `missing_at_bank`; one that shows up there is cleared. A break belongs to the date of its bank row, or of its record when it has none.
- The hourly job reconciles the last finished day and reruns the day before. A rerun with the same files and ledger writes nothing, keeps what operators decided, updates an open break whose type changed and clears an open one it no longer finds.
- An operator resolves a break with a reason. If money must move, they propose a correction between `bank_settlement_00` and `suspense` (customer money still to be placed) or `reconciliation_adjustments` (no one's money, such as a bank fee); another operator approves it, which posts it, or rejects it. The database refuses an approval by the proposer.
- `wallet_reconcile_break_oldest_unresolved_seconds` above a day, or `wallet_ledger_inconsistencies` above zero, needs an operator.

## Webhooks
- A merchant adds up to 5 HTTPS endpoints over gRPC and gets each one's secret once. Every approval, capture, release, expiry and refund of its payments is posted to each active endpoint as JSON, signed as the Standard Webhooks specification says; `webhook-id` is the delivery's ID, the same on every retry, so a merchant can drop repeats.
- Only a 2xx answer delivers. Otherwise the post is retried for about 27 hours, then the delivery is failed; the merchant reads its delivery log and redelivers. Webhooks report changes; the money already moved.

## Identifiers and references
- IDs are UUIDv7. A reference shown to a customer or sent to the bank is a separate short code (`TRF-` plus 10 base32 characters) that is unique and never reused.
