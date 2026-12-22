-- name: InsertSettlementFile :one
INSERT INTO settlement_files (id, business_date, source, sha256, line_count, imported_at)
VALUES (@id, @business_date, @source, @sha256, @line_count, @imported_at)
ON CONFLICT (business_date) DO NOTHING
RETURNING id;

-- name: GetSettlementFile :one
SELECT * FROM settlement_files WHERE business_date = @business_date;

-- Two runs of one date write its breaks one after the other; files are read-only, so no row lock.
-- name: LockBusinessDate :exec
SELECT pg_advisory_xact_lock(hashtextextended('reconcile:' || to_char(sqlc.arg(business_date)::date, 'YYYY-MM-DD'), 0));

-- name: InsertSettlementLines :copyfrom
INSERT INTO settlement_lines (id, file_id, line_number, raw, bank_transaction_id, direction, reference, amount, currency)
VALUES (@id, @file_id, @line_number, @raw, @bank_transaction_id, @direction, @reference, @amount, @currency);

-- name: SettlementLinesBetween :many
SELECT l.*, f.business_date
FROM settlement_lines l
JOIN settlement_files f ON f.id = l.file_id
WHERE f.business_date BETWEEN @first AND @last;

-- name: SettlementFileDates :many
SELECT business_date FROM settlement_files WHERE business_date BETWEEN @first AND @last;

-- Deposits and settled withdrawals are what the bank's file lists: money that moved at the bank.
-- name: SettledRecords :many
SELECT d.id, 'deposit'::text AS direction, d.bank_transaction_id, d.reference, d.amount, d.currency, d.created_at AS posted_at
FROM deposits d
WHERE d.created_at >= @from_time AND d.created_at < @to_time
UNION ALL
SELECT w.id, 'payout'::text, coalesce(w.bank_transaction_id, ''), w.reference, w.amount, w.currency, w.updated_at
FROM withdrawals w
WHERE w.status = 'succeeded' AND w.updated_at >= @from_time AND w.updated_at < @to_time;

-- name: BreaksOn :many
SELECT * FROM settlement_breaks WHERE business_date = @business_date;

-- name: InsertBreaks :copyfrom
INSERT INTO settlement_breaks (
  id, business_date, subject_id, type, status, line_id, record_id, record_direction, bank_amount, ledger_amount,
  currency, created_at, updated_at
) VALUES (
  @id, @business_date, @subject_id, @type, @status, @line_id, @record_id, @record_direction, @bank_amount,
  @ledger_amount, @currency, @created_at, @updated_at
);

-- One round trip for all the breaks a run changed, or the one an operator did.
-- name: UpdateBreaks :batchexec
UPDATE settlement_breaks
SET type = @type, status = @status, line_id = sqlc.narg(line_id), record_id = sqlc.narg(record_id),
  record_direction = sqlc.narg(record_direction), bank_amount = sqlc.narg(bank_amount),
  ledger_amount = sqlc.narg(ledger_amount), assignee_id = sqlc.narg(assignee_id), reason = sqlc.narg(reason),
  resolved_by = sqlc.narg(resolved_by), adjustment_amount = sqlc.narg(adjustment_amount),
  adjustment_direction = sqlc.narg(adjustment_direction), adjustment_account = sqlc.narg(adjustment_account),
  approved_by = sqlc.narg(approved_by), adjustment_entry_id = sqlc.narg(adjustment_entry_id),
  updated_at = @updated_at, resolved_at = sqlc.narg(resolved_at)
WHERE id = @id;

-- name: GetBreak :one
SELECT * FROM settlement_breaks WHERE id = @id;

-- name: LockBreak :one
SELECT * FROM settlement_breaks WHERE id = @id FOR UPDATE;

-- name: ListBreaks :many
SELECT * FROM settlement_breaks
WHERE id > @after
  AND (sqlc.narg(status)::text IS NULL OR status = sqlc.narg(status))
  AND (sqlc.narg(type)::text IS NULL OR type = sqlc.narg(type))
  AND (sqlc.narg(business_date)::date IS NULL OR business_date = sqlc.narg(business_date))
ORDER BY id
LIMIT @row_limit;

-- name: UnresolvedBreaks :many
SELECT type, count(*)::bigint AS count, min(created_at)::timestamptz AS oldest
FROM settlement_breaks
WHERE status <> 'resolved'
GROUP BY type;

-- name: StaffRole :one
SELECT role FROM users WHERE id = @id AND status = 'active';

-- A day's file and run are batch work: for this transaction only, a statement may take the reports' 60 s, and
-- a run may wait as long for another run of its date to finish, instead of the app's 5 s and 2 s.
-- name: AllowBatchStatements :exec
SELECT set_config('statement_timeout', '60s', true), set_config('lock_timeout', '60s', true);
