-- +goose Up
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '30s';

CREATE TABLE users (
  id uuid PRIMARY KEY DEFAULT uuidv7(),
  phone_number text,
  full_name text NOT NULL,
  password_hash text NOT NULL,
  role text NOT NULL DEFAULT 'customer',
  status text NOT NULL DEFAULT 'active',
  privacy_policy_version text NOT NULL,
  consented_at timestamptz NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT users_phone_number_check CHECK (phone_number ~ '^\+84[35789][0-9]{8}$'),
  CONSTRAINT users_full_name_check CHECK (length(full_name) BETWEEN 1 AND 100),
  CONSTRAINT users_role_check CHECK (role IN ('customer', 'support', 'operator', 'admin')),
  CONSTRAINT users_status_check CHECK (status IN ('active', 'closed')),
  CONSTRAINT users_closed_check CHECK ((status = 'closed') = (phone_number IS NULL)),
  CONSTRAINT users_privacy_policy_version_check CHECK (length(privacy_policy_version) BETWEEN 1 AND 32),
  CONSTRAINT users_phone_number_key UNIQUE (phone_number)
);

CREATE TABLE wallets (
  id uuid PRIMARY KEY DEFAULT uuidv7(),
  user_id uuid NOT NULL REFERENCES users (id),
  account_id uuid NOT NULL,
  currency text NOT NULL,
  status text NOT NULL DEFAULT 'active',
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT wallets_status_check CHECK (status IN ('active', 'frozen', 'closed')),
  CONSTRAINT wallets_user_id_currency_key UNIQUE (user_id, currency),
  CONSTRAINT wallets_account_id_key UNIQUE (account_id),
  CONSTRAINT wallets_account_id_currency_fkey FOREIGN KEY (account_id, currency)
    REFERENCES ledger_accounts (id, currency)
);

CREATE TABLE transaction_pins (
  user_id uuid PRIMARY KEY REFERENCES users (id),
  pin_hash text NOT NULL,
  failed_attempts bigint NOT NULL DEFAULT 0,
  locked_until timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT transaction_pins_failed_attempts_check CHECK (failed_attempts BETWEEN 0 AND 5)
);

CREATE TABLE sessions (
  id uuid PRIMARY KEY DEFAULT uuidv7(),
  user_id uuid NOT NULL REFERENCES users (id),
  expires_at timestamptz NOT NULL,
  revoked_at timestamptz,
  revoke_reason text,
  created_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT sessions_revoke_reason_check CHECK (revoke_reason IN ('logout', 'refresh_reuse', 'account_closed')),
  CONSTRAINT sessions_revoked_check CHECK ((revoked_at IS NULL) = (revoke_reason IS NULL))
);
CREATE INDEX sessions_user_id_idx ON sessions (user_id);

CREATE TABLE refresh_tokens (
  id uuid PRIMARY KEY DEFAULT uuidv7(),
  session_id uuid NOT NULL REFERENCES sessions (id),
  token_hash bytea NOT NULL,
  used_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT refresh_tokens_token_hash_check CHECK (length(token_hash) = 32),
  CONSTRAINT refresh_tokens_token_hash_key UNIQUE (token_hash)
);
CREATE INDEX refresh_tokens_session_id_idx ON refresh_tokens (session_id);

REVOKE UPDATE ON users, wallets, transaction_pins, sessions, refresh_tokens FROM wallet_app;
GRANT UPDATE (phone_number, full_name, password_hash, status, updated_at) ON users TO wallet_app;
GRANT UPDATE (status, updated_at) ON wallets TO wallet_app;
GRANT UPDATE (pin_hash, failed_attempts, locked_until, updated_at) ON transaction_pins TO wallet_app;
GRANT UPDATE (revoked_at, revoke_reason) ON sessions TO wallet_app;
GRANT UPDATE (used_at) ON refresh_tokens TO wallet_app;
