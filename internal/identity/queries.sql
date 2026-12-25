-- name: InsertUser :one
INSERT INTO users (phone_number, full_name, password_hash, role, privacy_policy_version, consented_at)
VALUES (@phone_number, @full_name, @password_hash, @role, @privacy_policy_version, @consented_at)
RETURNING id, created_at;

-- name: InsertWallet :one
INSERT INTO wallets (user_id, account_id, currency)
VALUES (@user_id, @account_id, @currency)
RETURNING id;

-- name: GetCredentials :one
SELECT id, password_hash, role
FROM users
WHERE phone_number = @phone_number AND status = 'active';

-- name: GetProfile :one
SELECT u.id, u.phone_number, u.full_name, u.role, u.status, u.created_at, w.id AS wallet_id
FROM users u
JOIN wallets w ON w.user_id = u.id AND w.currency = 'VND'
WHERE u.id = @id;

-- name: InsertSession :exec
INSERT INTO sessions (id, user_id, expires_at)
VALUES (@id, @user_id, @expires_at);

-- name: InsertRefreshToken :exec
INSERT INTO refresh_tokens (session_id, token_hash)
VALUES (@session_id, @token_hash);

-- name: LockRefreshToken :one
SELECT rt.id, rt.used_at, s.id AS session_id, s.user_id, s.expires_at, s.revoked_at, u.role
FROM refresh_tokens rt
JOIN sessions s ON s.id = rt.session_id
JOIN users u ON u.id = s.user_id
WHERE rt.token_hash = @token_hash
FOR UPDATE OF s, rt;

-- name: MarkRefreshTokenUsed :exec
UPDATE refresh_tokens SET used_at = @used_at WHERE id = @id;

-- name: RevokeSession :exec
UPDATE sessions SET revoked_at = @revoked_at, revoke_reason = @revoke_reason
WHERE id = @id AND revoked_at IS NULL;

-- name: GetPasswordHash :one
SELECT password_hash FROM users WHERE id = @id AND status = 'active';

-- name: UpsertPIN :exec
INSERT INTO transaction_pins (user_id, pin_hash)
VALUES (@user_id, @pin_hash)
ON CONFLICT (user_id) DO UPDATE
SET pin_hash = excluded.pin_hash, failed_attempts = 0, locked_until = NULL, lockouts = 0, updated_at = now();

-- name: LockPIN :one
SELECT p.pin_hash, p.failed_attempts, p.locked_until, p.lockouts, u.status
FROM transaction_pins p
JOIN users u ON u.id = p.user_id
WHERE p.user_id = @user_id
FOR UPDATE OF p;

-- name: SavePINAttempts :exec
UPDATE transaction_pins
SET failed_attempts = @failed_attempts, locked_until = @locked_until, lockouts = @lockouts, updated_at = now()
WHERE user_id = @user_id;

-- name: GetConsent :one
SELECT privacy_policy_version, consented_at FROM users WHERE id = @id;

-- name: GetWallet :one
SELECT id, account_id, currency, status, created_at FROM wallets WHERE user_id = @user_id AND currency = 'VND';

-- name: ListSessions :many
SELECT id, created_at, expires_at, revoked_at, revoke_reason
FROM sessions
WHERE user_id = @user_id
ORDER BY id DESC
LIMIT 1000;

-- name: LockWallet :one
SELECT id, account_id, status FROM wallets WHERE user_id = @user_id AND currency = 'VND' FOR UPDATE;

-- name: CloseUser :exec
UPDATE users
SET phone_number = NULL, full_name = 'Closed user', password_hash = '!', status = 'closed', updated_at = now()
WHERE id = @id;

-- name: CloseWallet :exec
UPDATE wallets SET status = 'closed', updated_at = now() WHERE id = @id;

-- name: RevokeUserSessions :exec
UPDATE sessions SET revoked_at = @revoked_at, revoke_reason = 'account_closed'
WHERE user_id = @user_id AND revoked_at IS NULL;

-- name: ClearPIN :exec
UPDATE transaction_pins
SET pin_hash = '!', failed_attempts = 0, locked_until = NULL, lockouts = 0, updated_at = now()
WHERE user_id = @user_id;

-- name: GetWalletByUser :one
SELECT * FROM wallets WHERE user_id = @user_id AND currency = 'VND';

-- name: GetWalletByID :one
SELECT * FROM wallets WHERE id = @id;

-- name: GetWalletByPhone :one
SELECT sqlc.embed(w)
FROM wallets w
JOIN users u ON u.id = w.user_id
WHERE u.phone_number = @phone_number AND w.currency = 'VND';

-- name: GetWalletStatuses :many
SELECT id, status FROM wallets WHERE id = ANY(@ids::uuid[]);

-- name: InsertMerchant :exec
INSERT INTO merchants (user_id, client_identity, created_at)
VALUES (@user_id, @client_identity, @created_at)
ON CONFLICT (user_id) DO NOTHING;

-- name: GetMerchantWallet :one
SELECT sqlc.embed(w)
FROM merchants m
JOIN users u ON u.id = m.user_id
JOIN wallets w ON w.user_id = m.user_id AND w.currency = 'VND'
WHERE m.client_identity = @client_identity AND u.status = 'active';

-- name: InsertReceiptAccount :exec
INSERT INTO wallet_receipt_accounts (wallet_id, shard, account_id, currency)
VALUES (@wallet_id, @shard, @account_id, @currency);

-- name: GetReceiptAccounts :many
SELECT r.account_id
FROM wallet_receipt_accounts r
JOIN wallets w ON w.id = r.wallet_id
WHERE w.account_id = @account_id
ORDER BY r.shard;

-- name: LockWalletByID :one
SELECT * FROM wallets WHERE id = @id FOR UPDATE;

-- name: SetWalletStatus :one
UPDATE wallets SET status = @status, updated_at = @updated_at WHERE id = @id
RETURNING updated_at;

-- name: GetActiveRole :one
SELECT role FROM users WHERE id = @id AND status = 'active';
