-- +goose Up
-- Every deposit and withdrawal locked one bank_settlement or withdrawals_in_flight row; sixteen spread the load.
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '30s';

UPDATE ledger_accounts SET code = code || '_00', updated_at = now()
WHERE code IN ('bank_settlement', 'withdrawals_in_flight');

INSERT INTO ledger_accounts (code, type, currency, allow_negative)
SELECT format('%s_%s', base.code, lpad(n::text, 2, '0')), base.type, 'VND', true
FROM (VALUES ('bank_settlement', 'asset'), ('withdrawals_in_flight', 'liability')) AS base (code, type)
CROSS JOIN generate_series(1, 15) AS n;
