-- +goose Up
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '30s';

-- One file per business date, as the bank sent it or an operator brought it.
CREATE TABLE settlement_files (
  id uuid PRIMARY KEY,
  business_date date NOT NULL,
  source text NOT NULL,
  sha256 bytea NOT NULL,
  line_count bigint NOT NULL,
  imported_at timestamptz NOT NULL,
  CONSTRAINT settlement_files_business_date_key UNIQUE (business_date),
  CONSTRAINT settlement_files_source_check CHECK (source IN ('bank', 'upload')),
  CONSTRAINT settlement_files_sha256_check CHECK (length(sha256) = 32),
  CONSTRAINT settlement_files_line_count_check CHECK (line_count >= 0)
);

-- raw is the line as the bank wrote it, kept for disputes.
CREATE TABLE settlement_lines (
  id uuid PRIMARY KEY,
  file_id uuid NOT NULL REFERENCES settlement_files (id),
  line_number bigint NOT NULL,
  raw text NOT NULL,
  bank_transaction_id text NOT NULL,
  direction text NOT NULL,
  reference text NOT NULL,
  amount bigint NOT NULL,
  currency text NOT NULL,
  CONSTRAINT settlement_lines_file_id_line_number_key UNIQUE (file_id, line_number),
  CONSTRAINT settlement_lines_line_number_check CHECK (line_number >= 2),
  CONSTRAINT settlement_lines_raw_check CHECK (length(raw) BETWEEN 1 AND 512),
  CONSTRAINT settlement_lines_bank_transaction_id_check CHECK (bank_transaction_id ~ '^[A-Za-z0-9_-]{1,64}$'),
  CONSTRAINT settlement_lines_direction_check CHECK (direction IN ('deposit', 'payout')),
  CONSTRAINT settlement_lines_reference_check CHECK (length(reference) BETWEEN 1 AND 64),
  CONSTRAINT settlement_lines_amount_check CHECK (amount > 0),
  CONSTRAINT settlement_lines_currency_check CHECK (currency ~ '^[A-Z]{3}$')
);

-- A break belongs to the line or ledger record it is about (subject_id), so a rerun finds it again.
CREATE TABLE settlement_breaks (
  id uuid PRIMARY KEY,
  business_date date NOT NULL,
  subject_id uuid NOT NULL,
  type text NOT NULL,
  status text NOT NULL,
  line_id uuid REFERENCES settlement_lines (id),
  record_id uuid,
  record_direction text,
  bank_amount bigint,
  ledger_amount bigint,
  currency text NOT NULL,
  assignee_id uuid REFERENCES users (id),
  reason text,
  resolved_by uuid REFERENCES users (id),
  adjustment_amount bigint,
  adjustment_direction text,
  adjustment_account text,
  approved_by uuid REFERENCES users (id),
  adjustment_entry_id uuid REFERENCES journal_entries (id),
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL,
  resolved_at timestamptz,
  CONSTRAINT settlement_breaks_subject_id_key UNIQUE (subject_id),
  CONSTRAINT settlement_breaks_adjustment_entry_id_key UNIQUE (adjustment_entry_id),
  CONSTRAINT settlement_breaks_type_check CHECK (
    type IN ('missing_at_bank', 'missing_in_ledger', 'amount_differs', 'reference_differs', 'duplicate', 'timing')
  ),
  CONSTRAINT settlement_breaks_status_check CHECK (status IN ('open', 'pending_approval', 'resolved')),
  CONSTRAINT settlement_breaks_line_check CHECK ((type IN ('missing_at_bank', 'timing')) = (line_id IS NULL)),
  CONSTRAINT settlement_breaks_record_check CHECK (
    (type IN ('missing_in_ledger', 'duplicate')) = (record_id IS NULL)
    AND (record_id IS NULL) = (record_direction IS NULL)
  ),
  CONSTRAINT settlement_breaks_record_direction_check CHECK (record_direction IN ('deposit', 'payout')),
  CONSTRAINT settlement_breaks_amounts_check CHECK (
    (bank_amount IS NULL OR bank_amount > 0) AND (ledger_amount IS NULL OR ledger_amount > 0)
  ),
  CONSTRAINT settlement_breaks_currency_check CHECK (currency ~ '^[A-Z]{3}$'),
  CONSTRAINT settlement_breaks_reason_check CHECK (length(reason) BETWEEN 1 AND 500),
  CONSTRAINT settlement_breaks_adjustment_check CHECK (
    (adjustment_amount IS NULL) = (adjustment_direction IS NULL)
    AND (adjustment_amount IS NULL) = (adjustment_account IS NULL)
    AND adjustment_amount > 0
    AND adjustment_direction IN ('bank_has_more', 'bank_has_less')
    AND adjustment_account IN ('suspense', 'reconciliation_adjustments')
  ),
  CONSTRAINT settlement_breaks_outcome_check CHECK (
    (status = 'open' AND reason IS NULL AND resolved_by IS NULL AND adjustment_amount IS NULL
      AND approved_by IS NULL AND adjustment_entry_id IS NULL AND resolved_at IS NULL)
    OR (status = 'pending_approval' AND reason IS NOT NULL AND resolved_by IS NOT NULL
      AND adjustment_amount IS NOT NULL AND approved_by IS NULL AND adjustment_entry_id IS NULL AND resolved_at IS NULL)
    OR (status = 'resolved' AND reason IS NOT NULL AND resolved_at IS NOT NULL
      AND (adjustment_amount IS NULL) = (adjustment_entry_id IS NULL)
      AND (adjustment_amount IS NULL) = (approved_by IS NULL))
  ),
  -- Maker-checker: the operator who proposes a correction does not approve it.
  CONSTRAINT settlement_breaks_approved_by_check CHECK (approved_by <> resolved_by)
);
CREATE INDEX settlement_breaks_business_date_idx ON settlement_breaks (business_date);
CREATE INDEX settlement_breaks_unresolved_created_at_idx ON settlement_breaks (created_at) WHERE status <> 'resolved';
CREATE INDEX settlement_breaks_line_id_idx ON settlement_breaks (line_id);

-- +goose StatementBegin
CREATE FUNCTION check_settlement_break_transition() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.status IS DISTINCT FROM OLD.status AND NOT (
    (OLD.status = 'open' AND NEW.status IN ('pending_approval', 'resolved'))
    OR (OLD.status = 'pending_approval' AND NEW.status IN ('open', 'resolved'))
  ) THEN
    RAISE EXCEPTION 'settlement break % cannot go from % to %', OLD.id, OLD.status, NEW.status
      USING ERRCODE = 'check_violation';
  END IF;
  IF OLD.status <> 'open' AND (NEW.type, NEW.line_id, NEW.record_id) IS DISTINCT FROM (OLD.type, OLD.line_id, OLD.record_id) THEN
    RAISE EXCEPTION 'settlement break % changes only while open', OLD.id USING ERRCODE = 'check_violation';
  END IF;
  RETURN NEW;
END
$$;
-- +goose StatementEnd

CREATE TRIGGER settlement_breaks_transition BEFORE UPDATE ON settlement_breaks
  FOR EACH ROW EXECUTE FUNCTION check_settlement_break_transition();

-- Corrections that are no one's money: bank fees, rounding at the bank, write-offs.
INSERT INTO ledger_accounts (code, type, currency, allow_negative)
VALUES ('reconciliation_adjustments', 'expense', 'VND', true);

REVOKE UPDATE ON settlement_files, settlement_lines, settlement_breaks FROM wallet_app;
GRANT UPDATE (
  type, status, line_id, record_id, record_direction, bank_amount, ledger_amount, assignee_id, reason, resolved_by,
  adjustment_amount, adjustment_direction, adjustment_account, approved_by, adjustment_entry_id, updated_at, resolved_at
) ON settlement_breaks TO wallet_app;
