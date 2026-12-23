-- +goose NO TRANSACTION
-- +goose Up
-- Built concurrently so withdrawals keep taking writes; metrics read only these rows.
SET lock_timeout = '2s';
SET statement_timeout = '10min';
-- goose runs this file outside a transaction, as CONCURRENTLY requires.
-- squawk-ignore ban-concurrent-index-creation-in-transaction
CREATE INDEX CONCURRENTLY IF NOT EXISTS withdrawals_unsettled_created_at_idx
  ON withdrawals (created_at) WHERE status IN ('pending', 'processing');
