-- +goose Up
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '30s';

-- A merchant's endpoint; its signing secret is sealed with a key from the environment, bound to the row.
CREATE TABLE webhook_endpoints (
  id uuid PRIMARY KEY,
  merchant_id uuid NOT NULL REFERENCES merchants (user_id),
  url text NOT NULL,
  secret_key_id text NOT NULL,
  secret_ciphertext bytea NOT NULL,
  status text NOT NULL,
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL,
  CONSTRAINT webhook_endpoints_url_check CHECK (length(url) BETWEEN 1 AND 2048),
  CONSTRAINT webhook_endpoints_status_check CHECK (status IN ('active', 'disabled'))
);
CREATE INDEX webhook_endpoints_merchant_id_idx ON webhook_endpoints (merchant_id) WHERE status = 'active';

-- One row per event and endpoint: the delivery log merchants read and redeliver from.
CREATE TABLE webhook_deliveries (
  id uuid PRIMARY KEY,
  endpoint_id uuid NOT NULL REFERENCES webhook_endpoints (id),
  event_id uuid NOT NULL,
  event_type text NOT NULL,
  payload jsonb NOT NULL,
  status text NOT NULL,
  attempts bigint NOT NULL,
  last_status_code bigint,
  last_error text,
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL,
  delivered_at timestamptz,
  CONSTRAINT webhook_deliveries_endpoint_id_event_id_key UNIQUE (endpoint_id, event_id),
  CONSTRAINT webhook_deliveries_event_type_check CHECK (event_type ~ '^[a-z][a-z_]{0,31}\.[a-z][a-z_]{0,31}$'),
  CONSTRAINT webhook_deliveries_payload_check CHECK (jsonb_typeof(payload) = 'object'),
  CONSTRAINT webhook_deliveries_status_check CHECK (status IN ('pending', 'succeeded', 'failed')),
  CONSTRAINT webhook_deliveries_attempts_check CHECK (attempts >= 0),
  CONSTRAINT webhook_deliveries_last_status_code_check CHECK (last_status_code BETWEEN 100 AND 599),
  CONSTRAINT webhook_deliveries_last_error_check CHECK (length(last_error) <= 500),
  CONSTRAINT webhook_deliveries_delivered_check CHECK ((status = 'succeeded') = (delivered_at IS NOT NULL))
);
CREATE INDEX webhook_deliveries_endpoint_id_id_idx ON webhook_deliveries (endpoint_id, id);

-- +goose StatementBegin
CREATE FUNCTION check_webhook_delivery_transition() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.status IS DISTINCT FROM OLD.status AND NOT (
    (OLD.status = 'pending' AND NEW.status IN ('succeeded', 'failed'))
    OR (OLD.status IN ('succeeded', 'failed') AND NEW.status = 'pending')
  ) THEN
    RAISE EXCEPTION 'webhook delivery % cannot go from % to %', OLD.id, OLD.status, NEW.status
      USING ERRCODE = 'check_violation';
  END IF;
  RETURN NEW;
END
$$;
-- +goose StatementEnd

CREATE TRIGGER webhook_deliveries_transition BEFORE UPDATE ON webhook_deliveries
  FOR EACH ROW EXECUTE FUNCTION check_webhook_delivery_transition();

REVOKE UPDATE ON webhook_endpoints, webhook_deliveries FROM wallet_app;
GRANT UPDATE (status, updated_at) ON webhook_endpoints TO wallet_app;
GRANT UPDATE (status, attempts, last_status_code, last_error, updated_at, delivered_at) ON webhook_deliveries TO wallet_app;
