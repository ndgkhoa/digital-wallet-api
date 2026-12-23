---
phase: 6
title: "Holds, refunds and the internal gRPC API"
status: completed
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
- Contract: `api/proto/wallet/v1/payment.proto`, `wallet.v1.PaymentService` with `CreatePayment`, `CapturePayment`, `ReleasePayment`, `RefundPayment`, `GetPayment` (`VerbNoun`, as `docs/code-standards.md` says). buf v1.76 with `lint: STANDARD`, `breaking: FILE` against `BASE_REF`, `buf format`; remote plugins pinned; code in `internal/grpcapi/gen`.
- Auth: mTLS, as the OWASP gRPC Security Cheat Sheet recommends for service-to-service calls. The client certificate's URI SAN (SPIFFE style) names a merchant; a certificate without one is refused.
- Merchants are users with the `merchant` role and a wallet, so they are ledger accounts and reuse the idempotency keys owned by users.
- Customer consent (decided 2026-12-22, at the user's request, after looking at PayPal Orders with intent AUTHORIZE, ZaloPay preauth and Alipay pre-authorization): the merchant's `CreatePayment` replaces `Authorize` and names no wallet; the customer approves it with their PIN at `POST /v1/payments/{id}/approve` within 15 minutes, and only that holds money. No customer decline: an unapproved payment expires, as those checkouts do.
- Postings: approval moves the amount from the customer's wallet to a `holds` shard; capture moves held money to the merchant; release and expiry return the rest; refund moves captured money from the merchant back, never more than captured. `holds` is sixteen accounts like `bank_settlement`.
- Limits count what a hold has not released, as `docs/business-rules.md` says.
- A periodic River job releases expired holds.
- Bruno: its docs say automated runs skip gRPC requests, but `bru` 4.4 runs them as HTTP and fails (`Unsupported protocol grpcs:`), so `payments/` requests carry the `grpc` tag and runs pass `--exclude-tags=grpc`. They are for the Bruno app; Go tests against a real gRPC server over TLS check the API end to end, and `grpcurl` was run against the compose stack.

## Implementation steps
1. Proto design and buf setup. Done.
2. Domain service for holds and refunds on top of `ledger.Post`: `internal/hold` with `Create`, approval in `Approvals`, `Capture` (partial, repeatable), `Release`, `Refund`, `ReleaseExpired`; merchants in `identity`; `holds` split into sixteen; limits count what a hold has not released. Done.
3. gRPC server with the otelgrpc stats handler, auth, recovery, deadlines and health. Reflection only outside production: `internal/grpcapi` over TLS 1.3 with required client certificates, `ErrorInfo` on every error, one `grpc call` log line; `wallet certs` and `make certs` for local certificates; the seeded merchant uses them. Done.
4. Tests: QC scenarios 12 to 14, concurrent capture and release, expiry with the fake clock: `TestCapture_PartlyThenReleaseTheRest` (QC 12), `TestReleaseExpired_ReturnsTheRestOnce` (QC 13), `TestRefund_ReturnsCapturedMoneyInParts` and `TestHold_RefusesWhatTheStateDoesNotAllow` (QC 14), `TestCapture_ConcurrentCallsNeverTakeMoreThanHeld`; gRPC end to end over mTLS in `internal/grpcapi`. Done.

## Success criteria
- [x] Capture after release, double capture, and refund above the captured amount all fail without posting: `TestHold_RefusesWhatTheStateDoesNotAllow` checks the journal is unchanged.
- [x] `buf breaking` is a required CI check: it runs in `lint-contracts`, which `develop` and `main` require.

## Review (2026-12-22)
Checked against `docs/code-review-checklist.md` before the pull request, and again after the approval step. Fixed: the proto promised the first result on a replay while the call answers the payment as it is now; a boolean parameter that switched validation; the payment description had no row in the personal data table. `TestHold_RefusesWhatTheStateDoesNotAllow` fails without the capture state check (checked once).

Open:
- No per-merchant rate limit on the gRPC API yet.
- A busy merchant's wallet account is locked by each of its captures and refunds.
