-- +goose NO TRANSACTION
-- +goose Up
-- Reconciliation reads a day of deposits and settled withdrawals; built concurrently so writes go on.
SET lock_timeout = '2s';
SET statement_timeout = '10min';
-- goose runs this file outside a transaction, as CONCURRENTLY requires.
-- squawk-ignore ban-concurrent-index-creation-in-transaction
CREATE INDEX CONCURRENTLY IF NOT EXISTS deposits_created_at_idx ON deposits (created_at);
-- squawk-ignore ban-concurrent-index-creation-in-transaction
CREATE INDEX CONCURRENTLY IF NOT EXISTS withdrawals_succeeded_updated_at_idx
  ON withdrawals (updated_at) WHERE status = 'succeeded';
