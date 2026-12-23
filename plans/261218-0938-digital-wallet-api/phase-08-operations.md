---
phase: 8
title: "Operations: audit, webhooks, telemetry"
status: completed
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

## Design (2026-12-22)
- Tracing: `otelriver` with trace propagation; a job's work span links to the span that inserted it rather than joining its trace, as OpenTelemetry's messaging conventions advise for work done later. The bank client opens a `bank.<operation>` client span and sends `traceparent` through `otelhttp`. The worker now exports traces too, as `digital-wallet-api-worker`.
- Metrics: gRPC gets the HTTP API's RED pair. Completed transfers and their value are counted in the HTTP adapter once per request that completed one, so a replay counts nothing; failed withdrawals are read from the database on each scrape (a final state, behind a partial index), so a retried job cannot count one twice.
- Audit: `audit_records` gains the client's IP and user agent from the request context (00013 is in no release, so it changed in place). Logins, refused passwords, logouts, a revoked session family, a new PIN, a lockout and a closed account are audited in their own transactions; operator actions and corrections already were. Limits are configuration, so there is no limit change to audit yet.
- Webhooks: the Standard Webhooks specification and its Go library (headers `webhook-id`, `webhook-timestamp`, `webhook-signature`, `whsec_` secrets), as Svix, Clerk and others use; the Svix retry schedule, about 27 hours, then failed and redeliverable. Secrets sealed with a new `platform/sealing` keyring shared with the bank account cipher. SSRF: https only, no redirects, no proxy, private, loopback, link-local, multicast and 100.64/10 refused at connect time after DNS resolution; `WALLET_WEBHOOK_ALLOW_PRIVATE_NETWORKS` only in local and test. Merchants manage endpoints and redeliver over a new `wallet.v1.WebhookService`; at most 5 endpoints each. A River client needs its workers before services that insert its jobs exist, so `jobs.LateEvents` is attached once the client is built.
- Observability profile: OpenTelemetry Collector 0.167 (OTLP traces to Tempo, the app containers' json-file logs to Loki), Prometheus v3.17 with the rules, Tempo 3.1 monolithic, Loki 3.7, Grafana 13.4 with the three data sources, logs linked to traces and a Wallet overview dashboard. App containers log to json-file, since Docker Desktop's default driver is not readable.
- Alerts: multi-window burn rate on the four HTTP objectives, plus the ledger check, suspense for a day, a withdrawal processing for 30 minutes, the bank breaker open for 5 minutes, a settlement break older than a day (ticket) and a missing target. `make lint-alerts` runs `promtool check config` and `promtool test rules` in CI.
- Backup: `pg_dump --create` keeps the database's owner and grants; `make restore` replaces the database, restarts the app and runs the new `wallet verify`. The weekly workflow seeds, backs up, restores into an empty stack and runs Bruno.

## Success criteria
- [x] One trace follows a request to its database writes and its webhook: on the stack, a `CapturePayment` trace holds the payment's writes and the job insert, and the worker's `river.work/webhook.requested` trace links to it and holds the post to the merchant and the recorded attempt. A transfer has no merchant webhook, so the payment flow is the one that shows it.
- [x] Every alert has a runbook entry: `docs/runbook.md`, one section per alert in `deploy/prometheus/alerts.yml`, each alert's `runbook_url` pointing to it.

## Review (2026-12-22)
Checked against `docs/code-review-checklist.md`. Fixed: `golangci-lint fmt` rewrote buf's output and an earlier commit carried it, so formatters now skip generated code; a reconciliation run waited only 2 s for another run of its date (`lock_timeout`), now 60 s like its statements; a webhook test secret and a reconciliation test key tripped gitleaks; the runbook promised tools that do not exist (freezing wallets, crediting from suspense). Live on the stack: deliveries to a receiver succeeded and were listed over gRPC, Tempo and Loki received traces and logs, Prometheus loaded the rules, the dashboard was provisioned, a backup restored with its owner and `wallet verify` passed, and Bruno ran 43/43 before and after the restore.

Open:
- No operator tool yet to credit a wallet from suspense; the runbook hands it to engineering.
- IP addresses in audit rows are kept 1 year by policy, but nothing deletes them yet.
- No per-merchant rate limit on the gRPC API (carried from the holds phase).
