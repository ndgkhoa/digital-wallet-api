-- name: ClaimKey :one
INSERT INTO idempotency_keys (user_id, key, operation, request_hash, locked_until, created_at, updated_at)
VALUES (@user_id, @key, @operation, @request_hash, @lease_until::timestamptz, @now, @now)
ON CONFLICT (user_id, key) DO UPDATE
SET locked_until = excluded.locked_until, updated_at = excluded.updated_at
WHERE idempotency_keys.locked_until <= excluded.updated_at
  AND idempotency_keys.operation = excluded.operation
  AND idempotency_keys.request_hash = excluded.request_hash
RETURNING locked_until;

-- name: GetKey :one
SELECT operation, request_hash, locked_until, result_id, error_code
FROM idempotency_keys
WHERE user_id = @user_id AND key = @key;

-- name: FinishKey :execrows
UPDATE idempotency_keys
SET locked_until = NULL, result_id = sqlc.narg(result_id), error_code = sqlc.narg(error_code), updated_at = @now
WHERE user_id = @user_id AND key = @key AND locked_until = @lease_until::timestamptz;

-- name: ReleaseKey :exec
UPDATE idempotency_keys
SET locked_until = @now::timestamptz, updated_at = @now
WHERE user_id = @user_id AND key = @key AND locked_until = @lease_until::timestamptz;
