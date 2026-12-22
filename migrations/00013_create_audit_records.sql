-- +goose Up
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '30s';

-- Who did what, written in the transaction of the action; rows never change.
CREATE TABLE audit_records (
  id uuid PRIMARY KEY,
  actor_id uuid REFERENCES users (id),
  action text NOT NULL,
  subject_id uuid NOT NULL,
  details jsonb NOT NULL,
  created_at timestamptz NOT NULL,
  CONSTRAINT audit_records_action_check CHECK (action ~ '^[a-z][a-z_]{0,31}\.[a-z][a-z_]{0,31}$'),
  CONSTRAINT audit_records_details_check CHECK (jsonb_typeof(details) = 'object')
);
CREATE INDEX audit_records_subject_id_created_at_idx ON audit_records (subject_id, created_at);

REVOKE UPDATE ON audit_records FROM wallet_app;
