-- +goose Up
-- Every capture and transfer to a merchant locked its one wallet account; sixteen receipt accounts spread the load.
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '30s';

CREATE TABLE wallet_receipt_accounts (
  wallet_id uuid NOT NULL REFERENCES wallets (id),
  shard bigint NOT NULL,
  account_id uuid NOT NULL,
  currency text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT wallet_receipt_accounts_pkey PRIMARY KEY (wallet_id, shard),
  CONSTRAINT wallet_receipt_accounts_shard_check CHECK (shard BETWEEN 0 AND 15),
  CONSTRAINT wallet_receipt_accounts_account_id_key UNIQUE (account_id),
  CONSTRAINT wallet_receipt_accounts_account_id_currency_fkey FOREIGN KEY (account_id, currency)
    REFERENCES ledger_accounts (id, currency)
);

REVOKE UPDATE ON wallet_receipt_accounts FROM wallet_app;

CREATE TEMPORARY TABLE merchant_receipt_slots ON COMMIT DROP AS
SELECT w.id AS wallet_id, n::bigint AS shard, uuidv7() AS account_id, w.currency
FROM wallets w
JOIN users u ON u.id = w.user_id
CROSS JOIN generate_series(0, 15) AS n
WHERE u.role = 'merchant';

INSERT INTO ledger_accounts (id, type, currency)
SELECT account_id, 'liability', currency FROM merchant_receipt_slots;

INSERT INTO wallet_receipt_accounts (wallet_id, shard, account_id, currency)
SELECT wallet_id, shard, account_id, currency FROM merchant_receipt_slots;
