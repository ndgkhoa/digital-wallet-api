-- name: InsertTransfer :exec
INSERT INTO transfers (
  id, reference, sender_wallet_id, recipient_wallet_id, amount, fee, currency, note, status, failure_code, entry_id, created_at
) VALUES (
  @id, @reference, @sender_wallet_id, @recipient_wallet_id, @amount, @fee, @currency, @note, @status,
  sqlc.narg(failure_code), sqlc.narg(entry_id), @created_at
);

-- name: GetTransfer :one
SELECT * FROM transfers WHERE id = @id;

-- name: SumSent :one
SELECT
  coalesce(sum(amount) FILTER (WHERE created_at >= @day_start), 0)::bigint AS day,
  coalesce(sum(amount), 0)::bigint AS month
FROM transfers
WHERE sender_wallet_id = @wallet_id AND status = 'completed' AND created_at >= @month_start AND created_at < @until;

-- name: ListTransfers :many
SELECT * FROM transfers
WHERE (sender_wallet_id = @wallet_id OR (recipient_wallet_id = @wallet_id AND status = 'completed'))
  AND (sqlc.narg(before_id)::uuid IS NULL OR id < sqlc.narg(before_id)::uuid)
ORDER BY id DESC
LIMIT @row_limit;
