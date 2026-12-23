-- +goose Up
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '30s';

CREATE TABLE withdrawals (
  id uuid PRIMARY KEY,
  reference text NOT NULL,
  wallet_id uuid NOT NULL REFERENCES wallets (id),
  account_id uuid NOT NULL,
  amount bigint NOT NULL,
  currency text NOT NULL,
  bank_account_key_id text NOT NULL,
  bank_account_ciphertext bytea NOT NULL,
  bank_account_last4 text NOT NULL,
  bank_account_hmac bytea NOT NULL,
  status text NOT NULL,
  failure_reason text,
  bank_transaction_id text,
  hold_entry_id uuid NOT NULL REFERENCES journal_entries (id),
  final_entry_id uuid REFERENCES journal_entries (id),
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL,
  CONSTRAINT withdrawals_reference_check CHECK (reference ~ '^WDR-[A-Z2-7]{10}$'),
  CONSTRAINT withdrawals_reference_key UNIQUE (reference),
  CONSTRAINT withdrawals_account_id_currency_fkey FOREIGN KEY (account_id, currency)
    REFERENCES ledger_accounts (id, currency),
  CONSTRAINT withdrawals_amount_check CHECK (amount > 0),
  CONSTRAINT withdrawals_currency_check CHECK (currency ~ '^[A-Z]{3}$'),
  CONSTRAINT withdrawals_bank_account_last4_check CHECK (bank_account_last4 ~ '^[0-9]{4}$'),
  CONSTRAINT withdrawals_bank_account_hmac_check CHECK (length(bank_account_hmac) = 32),
  CONSTRAINT withdrawals_status_check CHECK (status IN ('pending', 'processing', 'succeeded', 'failed')),
  CONSTRAINT withdrawals_failure_reason_check CHECK (failure_reason ~ '^[a-z][a-z_]{0,63}$'),
  CONSTRAINT withdrawals_bank_transaction_id_check CHECK (length(bank_transaction_id) BETWEEN 1 AND 64),
  CONSTRAINT withdrawals_outcome_check CHECK (
    (status IN ('pending', 'processing') AND final_entry_id IS NULL AND failure_reason IS NULL)
    OR (status = 'succeeded' AND final_entry_id IS NOT NULL AND failure_reason IS NULL)
    OR (status = 'failed' AND final_entry_id IS NOT NULL AND failure_reason IS NOT NULL)
  ),
  CONSTRAINT withdrawals_hold_entry_id_key UNIQUE (hold_entry_id),
  CONSTRAINT withdrawals_final_entry_id_key UNIQUE (final_entry_id)
);
CREATE INDEX withdrawals_wallet_id_created_at_idx ON withdrawals (wallet_id, created_at) WHERE status <> 'failed';

-- +goose StatementBegin
CREATE FUNCTION check_withdrawal_transition() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.status IS DISTINCT FROM OLD.status AND NOT (
    (OLD.status = 'pending' AND NEW.status IN ('processing', 'succeeded', 'failed'))
    OR (OLD.status = 'processing' AND NEW.status IN ('succeeded', 'failed'))
  ) THEN
    RAISE EXCEPTION 'withdrawal % cannot go from % to %', OLD.id, OLD.status, NEW.status
      USING ERRCODE = 'check_violation';
  END IF;
  RETURN NEW;
END
$$;
-- +goose StatementEnd

CREATE TRIGGER withdrawals_transition BEFORE UPDATE ON withdrawals
  FOR EACH ROW EXECUTE FUNCTION check_withdrawal_transition();

-- Limits count every withdrawal that has not failed, beside completed transfers.
CREATE VIEW wallet_outgoing AS
  SELECT sender_wallet_id AS wallet_id, amount, created_at FROM transfers WHERE status = 'completed'
  UNION ALL
  SELECT wallet_id, amount, created_at FROM withdrawals WHERE status <> 'failed';

REVOKE UPDATE ON withdrawals FROM wallet_app;
GRANT UPDATE (status, failure_reason, bank_transaction_id, final_entry_id, updated_at) ON withdrawals TO wallet_app;
