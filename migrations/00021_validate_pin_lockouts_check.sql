-- +goose Up
-- Its own transaction, so validating the new check does not hold the lock of adding the column.
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '30s';

ALTER TABLE transaction_pins VALIDATE CONSTRAINT transaction_pins_lockouts_check;
