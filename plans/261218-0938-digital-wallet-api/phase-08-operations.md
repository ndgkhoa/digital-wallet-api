---
phase: 8
title: "Operations: audit, webhooks, telemetry"
status: pending
priority: P2
dependencies: [4, 5]
---

# Phase 08: Operations: audit, webhooks, telemetry

## Overview
What an on-call engineer and a compliance officer need: who did what, what happened, and when something is wrong.

## Requirements
- Audit log: an append-only table written in the same transaction as the action, for logins, PIN changes, operator actions, limit changes and adjustments.
- Outgoing webhooks for merchants: signed (HMAC with timestamp), retried with backoff through River, a delivery log, manual redelivery.
- Traces across HTTP, gRPC, pgx (otelpgx), River and the bank client. RED metrics per endpoint. Business metrics: transfer count and value, failed withdrawals, open breaks, ledger verify result.
- Compose profile `observability`: OpenTelemetry Collector, Prometheus, Grafana with provisioned dashboards, Tempo, Loki.
- Alert rules in `deploy/prometheus/alerts.yml` from `docs/service-level-objectives.md` (multi-window burn rate), each with a section in `docs/runbook.md` written from `docs/templates/runbook.md`. The suspense and stuck-withdrawal pages use `wallet_funding_suspense_balance_minor` and `wallet_funding_withdrawal_oldest_unsettled_seconds`; the reconciliation pages use `wallet_reconcile_break_oldest_unresolved_seconds` above a day and `wallet_ledger_inconsistencies` above zero; all are already exported by `wallet worker`.
- The audit log started with reconciliation (`internal/audit`); logins, PIN changes and limit changes write to it too.
- `make backup` and `make restore`; the restore test from the release checklist runs weekly in CI.

## Success criteria
- [ ] One trace follows a transfer from the HTTP request to its database writes and its webhook.
- [ ] Every alert has a runbook entry that an engineer new to the project can follow.
