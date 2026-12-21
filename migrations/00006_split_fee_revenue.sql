-- +goose Up
-- Every transfer with a fee credited one fee_revenue row, so they all queued on its lock. Sixteen accounts
-- spread that load; fee revenue is their sum.
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '30s';

UPDATE ledger_accounts SET code = 'fee_revenue_00', updated_at = now() WHERE code = 'fee_revenue';

INSERT INTO ledger_accounts (code, type, currency, allow_negative)
SELECT format('fee_revenue_%s', lpad(n::text, 2, '0')), 'revenue', 'VND', true
FROM generate_series(1, 15) AS n;
