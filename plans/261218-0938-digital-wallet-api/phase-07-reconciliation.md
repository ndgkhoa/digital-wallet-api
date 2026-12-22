---
phase: 7
title: "Reconciliation"
status: completed
priority: P2
dependencies: [5]
---

# Phase 07: Reconciliation

## Overview
Every day, prove that our books match the bank's, and give operators a list of differences to resolve.

## Requirements
- Import the bank's settlement file, from the simulator or uploaded by an operator. Parse strictly and keep the raw lines.
- Matching in tiers: exact on bank reference and amount; then reference only (amount break); then amount within a date window (reference break). Anything left on either side is a break.
- Break types: missing at bank, missing in ledger, amount differs, duplicate, timing (settles the next day).
- Operator API: list breaks, assign, resolve with a reason. A resolution that moves money posts an adjusting entry approved by a second operator.
- `wallet reconcile --date` command and a daily River job. Metrics for open breaks and their age; an alert when a break is older than a day.
- `ledger.Verify` runs inside the daily job and sets `wallet_ledger_inconsistencies` to the number of accounts and entries it lists.

## Design (2026-12-22)
Researched against bank reconciliation tools (Oracle Cash Management, Workday, NetSuite): rules go from strict to loose, an exact rule first; a date tolerance is anchored on the ledger side; a correction is a documented adjusting entry, reviewed by someone other than who made it.
- Bank reference is the bank's transaction ID, which deposits and settled withdrawals already store. Tiers: ID and amount; ID alone (`amount_differs`); direction and amount within one day, the same day first (`reference_differs`). `reference_differs` is the sixth break type, named after what the requirements call a reference break.
- Window: a date is matched against the files and ledger records of the day before, the day and the day after. A break belongs to the date of its bank row, or of its record when it has none, so overlapping windows never report one thing twice. `Match` is a pure function: same window, same breaks, in any input order.
- Timing: a record no file shows is `timing` until the next day's file is in, then `missing_at_bank`; one that shows up there is cleared. A rerun updates open breaks, clears open ones it no longer finds and never touches what operators decided.
- Storage: `settlement_files` (one per date; its SHA-256 makes the same bytes a no-op), `settlement_lines` (raw text kept), `settlement_breaks` (unique per line or record; transitions and maker-checker checked in the database). Files and lines are insert-only for the app role, so a run takes an advisory lock per date rather than a row lock, which would need `UPDATE` rights.
- Corrections: between `bank_settlement_00` and `suspense` (customer money still to place) or the new `reconciliation_adjustments` account (no one's money, such as a bank fee). The proposer cannot approve or reject; approval takes an idempotency key.
- Audit: a small `internal/audit` (append-only `audit_records`, written in the action's transaction) for operator actions and imports; logins, PIN changes and limit changes join it in the operations phase.
- Upload: an operator brings a file with `wallet reconcile --date D --file F`, not over HTTP, whose bodies stop at 64 KiB.
- Job: `reconciliation.due` every hour and at start, since the bank's file time is not fixed; it checks the ledger first, then reconciles yesterday and reruns the day before. Its 100 s timeout stays below River's 2 min rescue of stuck jobs. The day's import and run, and the ledger check, get the reports' 60 s statement timeout.
- Simulator faults for each break: `omit-from-file`, `duplicate-in-file`, `renumber-in-file`, `settle-next-day`, `no-callback`, with the existing `wrong-amount`.

## Implementation steps
1. File parser with a fuzz test: `reconcile.ParseFile`, `FuzzParseFile`. Done.
2. Matching as pure functions with table and property tests: `reconcile.Match`, `TestMatch`, `TestMatch_Invariants`, `TestMatch_CleanDayHasNoBreaks`. Done.
3. Storage, job, operator endpoints, audit records: migrations 00013 to 00015, `reconcile.Service`, `jobs.ReconciliationDueWorker`, `/v1/admin/settlement-breaks`, `wallet reconcile`, gauges in the worker. Done.
4. QC scenario 16, and a 100,000-line file processed within one minute: `TestReconcile_SettlementFileWithAMissingAnExtraAndAWrongAmount`; `TestRun_HundredThousandLinesWithinAMinute` imports and runs it in about 5 s. Done.

## Success criteria
- [x] Running reconciliation twice for the same day gives the same breaks: `TestRun_TwiceGivesTheSameBreaks`, `TestRun_RunsOfOneDayAtOnceWriteItsBreaksOnce` (fails without the date lock, checked once), `TestDaily_ReconcilesYesterdayAndRerunsTheDayBefore`.
- [x] Every break type is produced by an end-to-end test through the simulator's fault settings: `TestReconcile_FindsEveryBreakTheBankCanMake` runs real deposits and withdrawals through the bank client against the simulator.

## Review (2026-12-22)
Checked against `docs/code-review-checklist.md`. Fixed: a run updated changed breaks one query each, now one batch; the ledger check and a day's run ran under the app's 5 s statement timeout; a job timeout above River's stuck-job rescue would have started a slow run twice; no test of two approvals or two runs at once. `EXPLAIN` on the stack: every query uses an index. Live: an uploaded file with a duplicate and an unknown deposit gave two breaks, a rerun opened none, the proposer's approval was 403 and a second operator's posted once and replayed with the same key; Bruno 43/43.

Moved with the owner's OK (2026-12-22): the alert rule (oldest unresolved break above a day, ledger inconsistencies above zero) moves to the operations phase, which adds `deploy/prometheus/alerts.yml`, its check and a runbook entry for every alert. Both gauges are exported by `wallet worker` now.

Open:
- A break shows the line's ID but not the bank's row text; operators read it from the database until a line endpoint is needed.
