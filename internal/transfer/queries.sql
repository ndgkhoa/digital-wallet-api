-- name: InsertTransfer :exec
INSERT INTO transfers (
  id, reference, sender_wallet_id, recipient_wallet_id, amount, fee, currency, note, status, failure_code, entry_id, created_at
) VALUES (
  @id, @reference, @sender_wallet_id, @recipient_wallet_id, @amount, @fee, @currency, @note, @status,
  sqlc.narg(failure_code), sqlc.narg(entry_id), @created_at
);

-- name: GetTransfer :one
SELECT * FROM transfers WHERE id = @id;

-- name: ListTransfers :many
SELECT * FROM transfers
WHERE (sender_wallet_id = @wallet_id OR (recipient_wallet_id = @wallet_id AND status = 'completed'))
  AND (sqlc.narg(before_id)::uuid IS NULL OR id < sqlc.narg(before_id)::uuid)
ORDER BY id DESC
LIMIT @row_limit;

-- Finished keys must name a transfer, and every completed transfer must be named by a key; the checker counts both.
-- name: TransferKeyMismatches :one
SELECT
  (SELECT count(*) FROM idempotency_keys k
   WHERE k.operation = 'transfer' AND k.result_id IS NOT NULL
     AND NOT EXISTS (SELECT 1 FROM transfers t WHERE t.id = k.result_id))::bigint AS keys_without_transfer,
  (SELECT count(*) FROM transfers t
   WHERE t.status = 'completed'
     AND NOT EXISTS (SELECT 1 FROM idempotency_keys k WHERE k.operation = 'transfer' AND k.result_id = t.id))::bigint AS transfers_without_key;
