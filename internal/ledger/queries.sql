-- name: InsertAccount :one
INSERT INTO ledger_accounts (type, currency, allow_negative)
VALUES (@type, @currency, @allow_negative)
RETURNING *;

-- name: GetAccount :one
SELECT * FROM ledger_accounts WHERE id = @id;

-- name: GetSystemAccount :one
SELECT * FROM ledger_accounts WHERE code = @code AND currency = @currency;

-- Locking in id order means two entries can never wait on each other.
-- name: LockAccounts :many
SELECT * FROM ledger_accounts WHERE id = ANY(@ids::uuid[]) ORDER BY id FOR UPDATE;

-- name: InsertEntry :one
INSERT INTO journal_entries (id, kind, reference)
VALUES (@id, @kind, @reference)
ON CONFLICT (kind, reference) DO NOTHING
RETURNING created_at;

-- name: InsertPostings :exec
INSERT INTO postings (entry_id, account_id, amount, currency, balance_after, account_version)
SELECT @entry_id::uuid, unnest(@account_ids::uuid[]), unnest(@amounts::bigint[]), unnest(@currencies::text[]),
  unnest(@balances_after::bigint[]), unnest(@account_versions::bigint[]);

-- name: SaveBalances :exec
UPDATE ledger_accounts AS a
SET debits = b.debits, credits = b.credits, version = b.version, updated_at = now()
FROM (
  SELECT unnest(@ids::uuid[]) AS id, unnest(@debits::bigint[]) AS debits,
    unnest(@credits::bigint[]) AS credits, unnest(@versions::bigint[]) AS version
) AS b
WHERE a.id = b.id;

-- name: ListBalanceMismatches :many
SELECT a.id
FROM ledger_accounts AS a
LEFT JOIN postings AS p ON p.account_id = a.id
GROUP BY a.id
HAVING a.debits <> coalesce(sum(p.amount) FILTER (WHERE p.amount > 0), 0)
    OR a.credits <> coalesce(-sum(p.amount) FILTER (WHERE p.amount < 0), 0)
    OR a.version <> count(p.id)
    OR coalesce((array_agg(p.balance_after ORDER BY p.account_version DESC))[1], 0)
      <> CASE WHEN a.type IN ('asset', 'expense') THEN a.debits - a.credits ELSE a.credits - a.debits END
ORDER BY a.id;

-- name: ListUnbalancedEntries :many
SELECT DISTINCT entry_id
FROM postings
GROUP BY entry_id, currency
HAVING sum(amount) <> 0
ORDER BY entry_id;

-- name: ListPostings :many
SELECT p.id, p.entry_id, e.kind, e.reference, p.amount, p.currency, p.balance_after, p.account_version, p.created_at
FROM postings p
JOIN journal_entries e ON e.id = p.entry_id
WHERE p.account_id = @account_id AND (sqlc.narg(before_id)::uuid IS NULL OR p.id < sqlc.narg(before_id)::uuid)
ORDER BY p.id DESC
LIMIT @row_limit;

-- The check reads every posting, so it gets the reports' 60 s instead of the app's 5 s, for its transaction only.
-- name: AllowReportStatements :exec
SELECT set_config('statement_timeout', '60s', true);
