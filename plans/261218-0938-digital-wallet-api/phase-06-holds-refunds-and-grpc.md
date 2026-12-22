---
phase: 6
title: "Holds, refunds and the internal gRPC API"
status: in-progress
priority: P2
dependencies: [4]
---

# Phase 06: Holds, refunds and the internal gRPC API

## Overview
Lets other internal services, such as a shop, reserve money, capture it later and refund it, over gRPC.

## Requirements
- Merchants are ledger accounts. Service clients authenticate with mTLS or a signed service token.
- `wallet.v1.PaymentService`: `Authorize`, `Capture` (partial allowed), `Release`, `Refund` (partial, never more than captured), `GetPayment`. Every call takes an idempotency key.
- Holds expire; a periodic River job releases expired ones.
- protovalidate rules on requests. Errors are gRPC statuses with details, mapped from domain errors in one table.
- `buf lint` and `buf breaking`; generated code committed; gRPC requests in the Bruno collection.

## Carried over
- `buf.yaml` v2 and `buf lint` and `buf breaking` in the `lint-contracts` gate.

## Design (2026-12-22)
- Contract: `api/proto/wallet/v1/payment.proto`, `wallet.v1.PaymentService` with `AuthorizePayment`, `CapturePayment`, `ReleasePayment`, `RefundPayment`, `GetPayment` (`VerbNoun`, as `docs/code-standards.md` says). buf v1.76 with `lint: STANDARD`, `breaking: FILE` against `BASE_REF`, `buf format`; remote plugins pinned; code in `internal/grpcapi/gen`.
- Auth: mTLS, as the OWASP gRPC Security Cheat Sheet recommends for service-to-service calls. The client certificate's URI SAN (SPIFFE style), or its CN, names a merchant.
- Merchants are users with the `merchant` role and a wallet, so they are ledger accounts and reuse the idempotency keys owned by users.
- Postings: authorize moves the amount from the customer's wallet to a `holds` shard; capture moves held money to the merchant; release and expiry return the rest; refund moves captured money from the merchant back, never more than captured. `holds` is sixteen accounts like `bank_settlement`.
- Limits count what a hold has not released, as `docs/business-rules.md` says.
- A periodic River job releases expired holds.
- Bruno: the CLI and the Collection Runner skip gRPC requests (Bruno docs, "Automation limitations"), so the collection's gRPC requests are for manual use; automated end-to-end checks are Go tests against a real gRPC server over TLS.

## Implementation steps
1. Proto design and buf setup. Done.
2. Domain service for holds and refunds on top of `ledger.Post`: `internal/hold` with `Authorize`, `Capture` (partial, repeatable), `Release`, `Refund`, `ReleaseExpired`; merchants in `identity`; `holds` split into sixteen; limits count what a hold has not released. Done.
3. gRPC server with the otelgrpc stats handler, auth, recovery, deadlines and health. Reflection only outside production.
4. Tests: QC scenarios 12 to 14, concurrent capture and release, expiry with the fake clock.

## Success criteria
- [ ] Capture after release, double capture, and refund above the captured amount all fail without posting.
- [ ] `buf breaking` is a required CI check.
