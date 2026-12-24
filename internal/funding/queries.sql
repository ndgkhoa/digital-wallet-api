-- name: InsertDepositReference :exec
INSERT INTO deposit_references (wallet_id, reference, created_at)
VALUES (@wallet_id, @reference, @created_at)
ON CONFLICT (wallet_id) DO NOTHING;

-- name: DepositReferenceByWallet :one
SELECT reference FROM deposit_references WHERE wallet_id = @wallet_id;

-- name: WalletIDByDepositReference :one
SELECT wallet_id FROM deposit_references WHERE reference = @reference;

-- name: InsertBankCallback :one
INSERT INTO bank_callbacks (id, bank_transaction_id, event_type, payload, received_at)
VALUES (@id, @bank_transaction_id, @event_type, @payload, @received_at)
ON CONFLICT (bank_transaction_id, event_type) DO NOTHING
RETURNING id;

-- name: DepositByBankTransaction :one
SELECT * FROM deposits WHERE bank_transaction_id = @bank_transaction_id;

-- name: InsertDeposit :exec
INSERT INTO deposits (id, bank_transaction_id, reference, wallet_id, amount, currency, status, entry_id, created_at)
VALUES (
  @id, @bank_transaction_id, @reference, sqlc.narg(wallet_id), @amount, @currency, @status, @entry_id, @created_at
);

-- name: InsertWithdrawal :exec
INSERT INTO withdrawals (
  id, reference, wallet_id, account_id, amount, currency, bank_account_key_id, bank_account_ciphertext,
  bank_account_last4, bank_account_hmac, status, hold_entry_id, created_at, updated_at
) VALUES (
  @id, @reference, @wallet_id, @account_id, @amount, @currency, @bank_account_key_id, @bank_account_ciphertext,
  @bank_account_last4, @bank_account_hmac, @status, @hold_entry_id, @created_at, @updated_at
);

-- name: GetWithdrawal :one
SELECT * FROM withdrawals WHERE id = @id;

-- Locked so the callback job and the payout job settle a withdrawal once.
-- name: LockWithdrawal :one
SELECT * FROM withdrawals WHERE id = @id FOR UPDATE;

-- name: WithdrawalIDByReference :one
SELECT id FROM withdrawals WHERE reference = @reference;

-- name: UpdateWithdrawal :exec
UPDATE withdrawals
SET status = @status, failure_reason = sqlc.narg(failure_reason), bank_transaction_id = sqlc.narg(bank_transaction_id),
  final_entry_id = sqlc.narg(final_entry_id), updated_at = @updated_at
WHERE id = @id;

-- name: UnsettledWithdrawals :many
SELECT status, count(*)::bigint AS count, min(created_at)::timestamptz AS oldest
FROM withdrawals
WHERE status IN ('pending', 'processing')
GROUP BY status;

-- A failed withdrawal stays failed, so the count only grows and is reported as a counter.
-- name: FailedWithdrawals :one
SELECT count(*)::bigint FROM withdrawals WHERE status = 'failed';

-- name: WithdrawalKeyMismatches :one
SELECT
  (SELECT count(*) FROM idempotency_keys k
   WHERE k.operation = 'withdrawal' AND k.result_id IS NOT NULL
     AND NOT EXISTS (SELECT 1 FROM withdrawals w WHERE w.id = k.result_id))::bigint AS keys_without_withdrawal,
  (SELECT count(*) FROM withdrawals w
   WHERE NOT EXISTS (SELECT 1 FROM idempotency_keys k WHERE k.operation = 'withdrawal' AND k.result_id = w.id))::bigint AS withdrawals_without_key;

-- What moved through the bank by our books, to compare with the bank's own totals.
-- name: BankTotals :one
SELECT
  (SELECT coalesce(sum(amount), 0) FROM deposits)::bigint AS deposited,
  (SELECT coalesce(sum(amount), 0) FROM withdrawals WHERE status = 'succeeded')::bigint AS paid_out,
  (SELECT count(*) FROM withdrawals WHERE status IN ('pending', 'processing'))::bigint AS unsettled;

-- name: SettledRecords :many
SELECT d.id, 'deposit'::text AS direction, d.bank_transaction_id, d.reference, d.amount, d.currency, d.created_at AS posted_at
FROM deposits d
WHERE d.created_at >= @from_time AND d.created_at < @to_time
UNION ALL
SELECT w.id, 'payout'::text, coalesce(w.bank_transaction_id, ''), w.reference, w.amount, w.currency, w.updated_at
FROM withdrawals w
WHERE w.status = 'succeeded' AND w.updated_at >= @from_time AND w.updated_at < @to_time;
