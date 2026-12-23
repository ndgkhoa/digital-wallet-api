# 0009. Serve merchants over gRPC with mutual TLS

- Status: accepted
- Date: 2026-12-22

## Context
Merchant services ask for payments, capture, release and refund them, and manage webhook endpoints. They are servers, not people: no login, no PIN, called from inside a partner's network.

## Options
| Option | For | Against |
|---|---|---|
| The public REST API with API keys | One API to document | Keys leak and are long-lived; machine and customer rules mixed in one surface |
| REST with mTLS | Strong identity | A second REST surface with its own conventions |
| gRPC with mTLS | Typed contract with `buf lint` and `buf breaking`; client certificates name the merchant; standard for service-to-service calls | Bruno's CLI cannot call it; clients need generated code or grpcurl |

## Decision
`wallet.v1.PaymentService` and `wallet.v1.WebhookService` over gRPC on their own port, requiring a client certificate whose identity is bound to one merchant. Customers approve payments in the REST API with their PIN.

## Consequences
- A merchant cannot act for another: the certificate decides who calls, not a field in the request.
- Errors map to gRPC status codes with the same `code` as REST in `ErrorInfo`.
- End-to-end tests of gRPC are Go tests; the Bruno gRPC requests run in the app, not in CI.
