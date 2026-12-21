-- +goose Up
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '30s';

CREATE TABLE idempotency_keys (
  user_id uuid NOT NULL REFERENCES users (id),
  key text NOT NULL,
  operation text NOT NULL,
  request_hash bytea NOT NULL,
  locked_until timestamptz,
  result_id uuid,
  error_code text,
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL,
  CONSTRAINT idempotency_keys_pkey PRIMARY KEY (user_id, key),
  CONSTRAINT idempotency_keys_key_check CHECK (key ~ '^[A-Za-z0-9_-]{16,64}$'),
  CONSTRAINT idempotency_keys_operation_check CHECK (operation ~ '^[a-z][a-z_]{0,63}$'),
  CONSTRAINT idempotency_keys_request_hash_check CHECK (length(request_hash) = 32),
  CONSTRAINT idempotency_keys_error_code_check CHECK (error_code ~ '^[a-z][a-z_]{0,63}$'),
  CONSTRAINT idempotency_keys_finished_check CHECK (
    (locked_until IS NULL) = (result_id IS NOT NULL OR error_code IS NOT NULL)
  )
);

CREATE TABLE transfers (
  id uuid PRIMARY KEY,
  reference text NOT NULL,
  sender_wallet_id uuid NOT NULL REFERENCES wallets (id),
  recipient_wallet_id uuid NOT NULL REFERENCES wallets (id),
  amount bigint NOT NULL,
  fee bigint NOT NULL,
  currency text NOT NULL,
  note text NOT NULL DEFAULT '',
  status text NOT NULL,
  failure_code text,
  entry_id uuid REFERENCES journal_entries (id),
  created_at timestamptz NOT NULL,
  CONSTRAINT transfers_reference_check CHECK (reference ~ '^TRF-[A-Z2-7]{10}$'),
  CONSTRAINT transfers_reference_key UNIQUE (reference),
  CONSTRAINT transfers_wallets_check CHECK (sender_wallet_id <> recipient_wallet_id),
  CONSTRAINT transfers_amount_check CHECK (amount > 0),
  CONSTRAINT transfers_fee_check CHECK (fee >= 0),
  CONSTRAINT transfers_currency_check CHECK (currency ~ '^[A-Z]{3}$'),
  CONSTRAINT transfers_note_check CHECK (length(note) <= 140),
  CONSTRAINT transfers_status_check CHECK (status IN ('completed', 'rejected')),
  CONSTRAINT transfers_failure_code_check CHECK (failure_code ~ '^[a-z][a-z_]{0,63}$'),
  CONSTRAINT transfers_outcome_check CHECK (
    (status = 'completed' AND entry_id IS NOT NULL AND failure_code IS NULL)
    OR (status = 'rejected' AND entry_id IS NULL AND failure_code IS NOT NULL)
  ),
  CONSTRAINT transfers_entry_id_key UNIQUE (entry_id)
);
CREATE INDEX transfers_sender_wallet_id_created_at_idx ON transfers (sender_wallet_id, created_at) WHERE status = 'completed';
CREATE INDEX transfers_sender_wallet_id_id_idx ON transfers (sender_wallet_id, id);
CREATE INDEX transfers_recipient_wallet_id_id_idx ON transfers (recipient_wallet_id, id);

REVOKE UPDATE ON idempotency_keys, transfers FROM wallet_app;
GRANT UPDATE (locked_until, result_id, error_code, updated_at) ON idempotency_keys TO wallet_app;
