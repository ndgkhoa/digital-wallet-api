---
title: digital-wallet-api
status: pending
created: 2026-12-18
---

# digital-wallet-api

Double-entry digital wallet backend in Go: wallets on an append-only ledger in Postgres, transfers that are safe to retry, deposits and withdrawals through a bank that may time out or call back twice, holds and refunds, daily reconciliation, and proof that no money is lost under load and crashes. Scope ends at a signed release; no hosted deployment.

## Standards
- [Tech stack and library usage](../../docs/tech-stack.md)
- [Code standards](../../docs/code-standards.md)
- [Architecture and patterns](../../docs/architecture-and-patterns.md)
- [Comment conventions](../../docs/comment-conventions.md)
- [Testing conventions](../../docs/testing-conventions.md)
- [Logging conventions](../../docs/logging-conventions.md)
- [Business rules](../../docs/business-rules.md)
- [Error codes](../../docs/error-codes.md)
- [Timeouts and failure modes](../../docs/timeouts-and-failure-modes.md)
- [Security and data protection](../../docs/security-and-data-protection.md)
- [Service level objectives](../../docs/service-level-objectives.md)
- [Versioning and compatibility](../../docs/versioning-and-compatibility.md)
- [Templates: ADR, runbook, incident report](../../docs/templates/)
- [Code review checklist](../../docs/code-review-checklist.md)
- [Quality assurance](../../docs/quality-assurance.md)

## Phases

| # | Phase | Status |
|---|---|---|
| 01 | [Repository, tooling and CI](phase-01-repository-tooling-and-ci.md) | completed |
| 02 | [Ledger core](phase-02-ledger-core.md) | completed |
| 03 | [Identity and access](phase-03-identity-and-access.md) | in-progress (PR #3, waiting for merge) |
| 04 | [Transfers](phase-04-transfers.md) | pending |
| 05 | [Bank simulator, deposits and withdrawals](phase-05-bank-deposits-and-withdrawals.md) | pending |
| 06 | [Holds, refunds and the internal gRPC API](phase-06-holds-refunds-and-grpc.md) | pending |
| 07 | [Reconciliation](phase-07-reconciliation.md) | pending |
| 08 | [Operations: audit, webhooks, telemetry](phase-08-operations.md) | pending |
| 09 | [Proof: load, faults and invariants](phase-09-proof-load-faults-invariants.md) | pending |
| 10 | [Documentation and release](phase-10-documentation-and-release.md) | pending |

Each phase ends with `make check` green, CI green, the review checklist passed, and small conventional commits on a branch merged into `develop`.

## Out of scope
Hosted staging or production, Kubernetes, microservices, Kafka, multiple currencies in one transfer, card payments, a web or mobile client, real bank or licence integration.

## Decisions
Confirmed by the owner on 2026-12-18:
1. Bruno collection in OpenCollection YAML, Bruno's current default.
2. Git hooks with lefthook.
3. Postgres 18, not the new 19.0.
4. Object-oriented design the Go way, with the patterns in `docs/architecture-and-patterns.md`.
