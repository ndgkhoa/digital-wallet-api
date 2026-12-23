-- +goose Up
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '30s';

CREATE TABLE ledger_accounts (
  id uuid PRIMARY KEY DEFAULT uuidv7(),
  code text,
  type text NOT NULL,
  currency text NOT NULL,
  allow_negative boolean NOT NULL DEFAULT false,
  debits bigint NOT NULL DEFAULT 0,
  credits bigint NOT NULL DEFAULT 0,
  version bigint NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT ledger_accounts_type_check CHECK (type IN ('asset', 'liability', 'revenue', 'expense')),
  CONSTRAINT ledger_accounts_currency_check CHECK (currency ~ '^[A-Z]{3}$'),
  CONSTRAINT ledger_accounts_totals_check CHECK (debits >= 0 AND credits >= 0),
  CONSTRAINT ledger_accounts_balance_check CHECK (
    allow_negative
    OR (type IN ('asset', 'expense') AND debits >= credits)
    OR (type IN ('liability', 'revenue') AND credits >= debits)
  ),
  CONSTRAINT ledger_accounts_code_currency_key UNIQUE (code, currency),
  CONSTRAINT ledger_accounts_id_currency_key UNIQUE (id, currency)
);

CREATE TABLE journal_entries (
  id uuid PRIMARY KEY DEFAULT uuidv7(),
  kind text NOT NULL,
  reference text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT journal_entries_kind_check CHECK (kind ~ '^[a-z][a-z_]{0,63}$'),
  CONSTRAINT journal_entries_reference_check CHECK (length(reference) BETWEEN 1 AND 128),
  CONSTRAINT journal_entries_kind_reference_key UNIQUE (kind, reference)
);

CREATE TABLE postings (
  id uuid PRIMARY KEY DEFAULT uuidv7(),
  entry_id uuid NOT NULL REFERENCES journal_entries (id),
  account_id uuid NOT NULL,
  amount bigint NOT NULL,
  currency text NOT NULL,
  balance_after bigint NOT NULL,
  account_version bigint NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT postings_amount_check CHECK (amount <> 0),
  CONSTRAINT postings_account_version_check CHECK (account_version > 0),
  CONSTRAINT postings_entry_id_account_id_key UNIQUE (entry_id, account_id),
  CONSTRAINT postings_account_id_account_version_key UNIQUE (account_id, account_version),
  CONSTRAINT postings_account_id_currency_fkey FOREIGN KEY (account_id, currency)
    REFERENCES ledger_accounts (id, currency)
);
CREATE INDEX postings_account_id_id_idx ON postings (account_id, id);

-- +goose StatementBegin
CREATE FUNCTION reject_journal_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION '% is append-only', TG_TABLE_NAME USING ERRCODE = 'restrict_violation';
END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION assert_journal_entry_balanced(entry uuid) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
  IF (SELECT count(*) FROM postings WHERE entry_id = entry) < 2 THEN
    RAISE EXCEPTION 'journal entry % has fewer than two postings', entry USING ERRCODE = 'check_violation';
  END IF;
  IF EXISTS (SELECT 1 FROM postings WHERE entry_id = entry GROUP BY currency HAVING sum(amount) <> 0) THEN
    RAISE EXCEPTION 'journal entry % does not balance', entry USING ERRCODE = 'check_violation';
  END IF;
END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION check_new_entry_balanced() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  PERFORM assert_journal_entry_balanced(NEW.id);
  RETURN NULL;
END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION check_posting_entry_balanced() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  PERFORM assert_journal_entry_balanced(NEW.entry_id);
  RETURN NULL;
END
$$;
-- +goose StatementEnd

CREATE TRIGGER journal_entries_append_only BEFORE UPDATE OR DELETE ON journal_entries
  FOR EACH ROW EXECUTE FUNCTION reject_journal_change();
CREATE TRIGGER postings_append_only BEFORE UPDATE OR DELETE ON postings
  FOR EACH ROW EXECUTE FUNCTION reject_journal_change();
CREATE TRIGGER journal_entries_no_truncate BEFORE TRUNCATE ON journal_entries
  FOR EACH STATEMENT EXECUTE FUNCTION reject_journal_change();
CREATE TRIGGER postings_no_truncate BEFORE TRUNCATE ON postings
  FOR EACH STATEMENT EXECUTE FUNCTION reject_journal_change();

CREATE CONSTRAINT TRIGGER journal_entries_balanced AFTER INSERT ON journal_entries
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION check_new_entry_balanced();
CREATE CONSTRAINT TRIGGER postings_balanced AFTER INSERT ON postings
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION check_posting_entry_balanced();

REVOKE UPDATE ON ledger_accounts, journal_entries, postings FROM wallet_app;
GRANT UPDATE (debits, credits, version, updated_at) ON ledger_accounts TO wallet_app;

INSERT INTO ledger_accounts (code, type, currency, allow_negative) VALUES
  ('bank_settlement', 'asset', 'VND', true),
  ('deposits_in_flight', 'asset', 'VND', true),
  ('withdrawals_in_flight', 'liability', 'VND', true),
  ('holds', 'liability', 'VND', true),
  ('fee_revenue', 'revenue', 'VND', true),
  ('suspense', 'liability', 'VND', true);

