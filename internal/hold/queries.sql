-- name: InsertHold :exec
INSERT INTO holds (
  id, reference, merchant_id, merchant_account_id, amount, currency, description,
  status, hold_seconds, expires_at, created_at, updated_at
) VALUES (
  @id, @reference, @merchant_id, @merchant_account_id, @amount, @currency, @description,
  @status, @hold_seconds, @expires_at, @created_at, @updated_at
);

-- name: InsertHoldOperation :exec
INSERT INTO hold_operations (id, hold_id, kind, amount, entry_id, created_at)
VALUES (@id, @hold_id, @kind, @amount, @entry_id, @created_at);

-- name: GetHold :one
SELECT * FROM holds WHERE id = @id;

-- The customer approving a payment sees who asks for it.
-- name: GetMerchantName :one
SELECT full_name FROM users WHERE id = @id;

-- Locked so concurrent captures, releases and refunds of one hold apply one at a time.
-- name: LockHold :one
SELECT * FROM holds WHERE id = @id FOR UPDATE;

-- name: UpdateHold :exec
UPDATE holds
SET wallet_id = @wallet_id, account_id = @account_id, captured = @captured, released = @released,
  refunded = @refunded, status = @status, authorized_at = @authorized_at, expires_at = @expires_at,
  updated_at = @updated_at
WHERE id = @id;

-- name: DueHoldIDs :many
SELECT id FROM holds
WHERE status IN ('pending', 'authorized') AND expires_at <= @now
ORDER BY expires_at
LIMIT @row_limit;
