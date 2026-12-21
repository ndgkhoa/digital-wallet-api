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
