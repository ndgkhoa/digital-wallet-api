-- +goose NO TRANSACTION
-- +goose Up
-- Metrics count failed withdrawals on every scrape; built concurrently so withdrawals keep taking writes.
SET lock_timeout = '2s';
SET statement_timeout = '10min';
-- goose runs this file outside a transaction, as CONCURRENTLY requires.
-- squawk-ignore ban-concurrent-index-creation-in-transaction
CREATE INDEX CONCURRENTLY IF NOT EXISTS withdrawals_failed_id_idx ON withdrawals (id) WHERE status = 'failed';
