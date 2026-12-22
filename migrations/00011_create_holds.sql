-- +goose Up
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '30s';

-- The wider check replaces the old one in this transaction; 00012 validates it on its own.
-- squawk-ignore ban-drop-constraint
ALTER TABLE users DROP CONSTRAINT users_role_check;
ALTER TABLE users ADD CONSTRAINT users_role_check
  CHECK (role IN ('customer', 'merchant', 'support', 'operator', 'admin')) NOT VALID;

-- client_identity is the URI SAN or common name of the merchant's client certificate.
CREATE TABLE merchants (
  user_id uuid PRIMARY KEY REFERENCES users (id),
  client_identity text NOT NULL,
  created_at timestamptz NOT NULL,
  CONSTRAINT merchants_client_identity_check CHECK (length(client_identity) BETWEEN 1 AND 255),
  CONSTRAINT merchants_client_identity_key UNIQUE (client_identity)
);

CREATE TABLE holds (
  id uuid PRIMARY KEY,
  reference text NOT NULL,
  merchant_id uuid NOT NULL REFERENCES merchants (user_id),
  merchant_account_id uuid NOT NULL,
  wallet_id uuid NOT NULL REFERENCES wallets (id),
  account_id uuid NOT NULL,
  amount bigint NOT NULL,
  captured bigint NOT NULL DEFAULT 0,
  released bigint NOT NULL DEFAULT 0,
  refunded bigint NOT NULL DEFAULT 0,
  currency text NOT NULL,
  description text NOT NULL DEFAULT '',
  status text NOT NULL,
  expires_at timestamptz NOT NULL,
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL,
  CONSTRAINT holds_reference_check CHECK (reference ~ '^PAY-[A-Z2-7]{10}$'),
  CONSTRAINT holds_reference_key UNIQUE (reference),
  CONSTRAINT holds_account_id_currency_fkey FOREIGN KEY (account_id, currency) REFERENCES ledger_accounts (id, currency),
  CONSTRAINT holds_merchant_account_id_currency_fkey FOREIGN KEY (merchant_account_id, currency)
    REFERENCES ledger_accounts (id, currency),
  CONSTRAINT holds_amount_check CHECK (amount > 0),
  CONSTRAINT holds_parts_check CHECK (captured >= 0 AND released >= 0 AND captured + released <= amount),
  CONSTRAINT holds_refunded_check CHECK (refunded >= 0 AND refunded <= captured),
  CONSTRAINT holds_currency_check CHECK (currency ~ '^[A-Z]{3}$'),
  CONSTRAINT holds_description_check CHECK (length(description) <= 140),
  CONSTRAINT holds_status_check CHECK (
    (status = 'authorized' AND captured + released < amount)
    OR (status = 'captured' AND captured = amount)
    OR (status IN ('released', 'expired') AND released > 0 AND captured + released = amount)
  )
);
CREATE INDEX holds_merchant_id_id_idx ON holds (merchant_id, id);
CREATE INDEX holds_wallet_id_created_at_idx ON holds (wallet_id, created_at);
CREATE INDEX holds_expires_at_idx ON holds (expires_at) WHERE status = 'authorized';

-- Each capture, release, expiry and refund is one row with its own journal entry.
CREATE TABLE hold_operations (
  id uuid PRIMARY KEY,
  hold_id uuid NOT NULL REFERENCES holds (id),
  kind text NOT NULL,
  amount bigint NOT NULL,
  entry_id uuid NOT NULL REFERENCES journal_entries (id),
  created_at timestamptz NOT NULL,
  CONSTRAINT hold_operations_kind_check CHECK (kind IN ('authorize', 'capture', 'release', 'expire', 'refund')),
  CONSTRAINT hold_operations_amount_check CHECK (amount > 0),
  CONSTRAINT hold_operations_entry_id_key UNIQUE (entry_id)
);
CREATE INDEX hold_operations_hold_id_idx ON hold_operations (hold_id);

-- +goose StatementBegin
CREATE FUNCTION check_hold_transition() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.status IS DISTINCT FROM OLD.status AND OLD.status <> 'authorized' THEN
    RAISE EXCEPTION 'hold % cannot go from % to %', OLD.id, OLD.status, NEW.status USING ERRCODE = 'check_violation';
  END IF;
  RETURN NEW;
END
$$;
-- +goose StatementEnd

CREATE TRIGGER holds_transition BEFORE UPDATE ON holds FOR EACH ROW EXECUTE FUNCTION check_hold_transition();

-- One holds row made every authorization queue on its lock; sixteen spread the load.
UPDATE ledger_accounts SET code = 'holds_00', updated_at = now() WHERE code = 'holds';
INSERT INTO ledger_accounts (code, type, currency, allow_negative)
SELECT format('holds_%s', lpad(n::text, 2, '0')), 'liability', 'VND', true FROM generate_series(1, 15) AS n;

-- Limits count what a hold has not released, beside transfers and withdrawals.
CREATE OR REPLACE VIEW wallet_outgoing AS
  SELECT sender_wallet_id AS wallet_id, amount, created_at FROM transfers WHERE status = 'completed'
  UNION ALL
  SELECT wallet_id, amount, created_at FROM withdrawals WHERE status <> 'failed'
  UNION ALL
  SELECT wallet_id, amount - released, created_at FROM holds WHERE amount > released;

REVOKE UPDATE ON merchants, holds, hold_operations FROM wallet_app;
GRANT UPDATE (captured, released, refunded, status, updated_at) ON holds TO wallet_app;
