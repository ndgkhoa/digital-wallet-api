-- name: InsertEndpoint :exec
INSERT INTO webhook_endpoints (id, merchant_id, url, secret_key_id, secret_ciphertext, status, created_at, updated_at)
VALUES (@id, @merchant_id, @url, @secret_key_id, @secret_ciphertext, @status, @created_at, @updated_at);

-- Two endpoints added at once cannot pass the limit together; merchants rows are not the app's to lock.
-- name: LockMerchantEndpoints :exec
SELECT pg_advisory_xact_lock(hashtextextended('webhook-endpoints:' || sqlc.arg(merchant_id)::uuid::text, 0));

-- name: CountActiveEndpoints :one
SELECT count(*)::bigint FROM webhook_endpoints WHERE merchant_id = @merchant_id AND status = 'active';

-- name: ActiveEndpointIDs :many
SELECT id FROM webhook_endpoints WHERE merchant_id = @merchant_id AND status = 'active' ORDER BY id;

-- name: DisableEndpoint :execrows
UPDATE webhook_endpoints SET status = 'disabled', updated_at = @updated_at
WHERE id = @id AND merchant_id = @merchant_id AND status = 'active';

-- name: InsertDelivery :exec
INSERT INTO webhook_deliveries (
  id, endpoint_id, event_id, event_type, payload, status, attempts, created_at, updated_at
) VALUES (@id, @endpoint_id, @event_id, @event_type, @payload, 'pending', 0, @created_at, @updated_at);

-- name: GetDelivery :one
SELECT d.*, e.merchant_id, e.url, e.secret_key_id, e.secret_ciphertext
FROM webhook_deliveries d JOIN webhook_endpoints e ON e.id = d.endpoint_id
WHERE d.id = @id;

-- name: LockDelivery :one
SELECT d.*, e.merchant_id, e.url, e.secret_key_id, e.secret_ciphertext
FROM webhook_deliveries d JOIN webhook_endpoints e ON e.id = d.endpoint_id
WHERE d.id = @id
FOR UPDATE OF d;

-- name: UpdateDelivery :exec
UPDATE webhook_deliveries
SET status = @status, attempts = @attempts, last_status_code = sqlc.narg(last_status_code),
  last_error = sqlc.narg(last_error), updated_at = @updated_at, delivered_at = sqlc.narg(delivered_at)
WHERE id = @id;

-- name: ListDeliveries :many
SELECT d.*, e.merchant_id, e.url, e.secret_key_id, e.secret_ciphertext
FROM webhook_deliveries d JOIN webhook_endpoints e ON e.id = d.endpoint_id
WHERE e.merchant_id = @merchant_id AND d.id < @before
ORDER BY d.id DESC
LIMIT @row_limit;
