-- +goose Up
-- After three lockouts in a row the PIN is blocked until its owner sets it again with the password.
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '30s';

ALTER TABLE transaction_pins ADD COLUMN lockouts bigint NOT NULL DEFAULT 0;
ALTER TABLE transaction_pins ADD CONSTRAINT transaction_pins_lockouts_check CHECK (lockouts BETWEEN 0 AND 3) NOT VALID;
GRANT UPDATE (lockouts) ON transaction_pins TO wallet_app;
