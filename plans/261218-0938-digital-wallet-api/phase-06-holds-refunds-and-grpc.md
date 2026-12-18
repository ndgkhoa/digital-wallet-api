---
phase: 6
title: "Holds, refunds and the internal gRPC API"
status: pending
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

## Implementation steps
1. Proto design and buf setup.
2. Domain service for holds and refunds on top of `ledger.Post`.
3. gRPC server with the otelgrpc stats handler, auth, recovery, deadlines and health. Reflection only outside production.
4. Tests: QC scenarios 12 to 14, concurrent capture and release, expiry with the fake clock.

## Success criteria
- [ ] Capture after release, double capture, and refund above the captured amount all fail without posting.
- [ ] `buf breaking` is a required CI check.
