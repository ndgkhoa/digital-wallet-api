-- +goose Up
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '30s';

CREATE TABLE deposit_references (
  wallet_id uuid PRIMARY KEY REFERENCES wallets (id),
  reference text NOT NULL,
  created_at timestamptz NOT NULL,
  CONSTRAINT deposit_references_reference_check CHECK (reference ~ '^DEP-[A-Z2-7]{10}$'),
  CONSTRAINT deposit_references_reference_key UNIQUE (reference)
);

-- bank_callbacks is the inbox: a callback is stored once, then confirmed with the bank by a job.
CREATE TABLE bank_callbacks (
  id uuid PRIMARY KEY,
  bank_transaction_id text NOT NULL,
  event_type text NOT NULL,
  payload jsonb NOT NULL,
  received_at timestamptz NOT NULL,
  CONSTRAINT bank_callbacks_bank_transaction_id_check CHECK (length(bank_transaction_id) BETWEEN 1 AND 64),
  CONSTRAINT bank_callbacks_event_type_check CHECK (event_type ~ '^[a-z][a-z_.]{0,63}$'),
  CONSTRAINT bank_callbacks_bank_transaction_id_event_type_key UNIQUE (bank_transaction_id, event_type)
);

CREATE TABLE deposits (
  id uuid PRIMARY KEY,
  bank_transaction_id text NOT NULL,
  reference text NOT NULL,
  wallet_id uuid REFERENCES wallets (id),
  amount bigint NOT NULL,
  currency text NOT NULL,
  status text NOT NULL,
  entry_id uuid NOT NULL REFERENCES journal_entries (id),
  created_at timestamptz NOT NULL,
  CONSTRAINT deposits_bank_transaction_id_key UNIQUE (bank_transaction_id),
  CONSTRAINT deposits_entry_id_key UNIQUE (entry_id),
  CONSTRAINT deposits_reference_check CHECK (length(reference) <= 64),
  CONSTRAINT deposits_amount_check CHECK (amount > 0),
  CONSTRAINT deposits_currency_check CHECK (currency ~ '^[A-Z]{3}$'),
  CONSTRAINT deposits_status_check CHECK (status IN ('credited', 'suspense')),
  CONSTRAINT deposits_wallet_check CHECK ((status = 'credited') = (wallet_id IS NOT NULL))
);

REVOKE UPDATE ON deposit_references, bank_callbacks, deposits FROM wallet_app;
