# API guide

How to call the wallet. The contract is [`api/openapi.yaml`](../api/openapi.yaml) for REST and [`api/proto/wallet/v1`](../api/proto/wallet/v1) for gRPC; this page explains what the contract cannot. Every request below is in the [Bruno collection](../bruno), with tests.

## REST at `:8080`

### Sign in
1. `POST /v1/users` registers a customer with a phone number, a password and the privacy policy version they accepted.
2. `POST /v1/sessions` with the phone number and password returns an access token (an EdDSA JWT, 15 minutes) and a refresh token.
3. Send `Authorization: Bearer <access token>`. Before it expires, `POST /v1/sessions/refresh` trades the refresh token for a new pair; each refresh token works once, and reusing one ends the session.
4. `DELETE /v1/sessions/current` signs out.

A customer sets a six-digit transaction PIN with `PUT /v1/me/pin`, which asks for the password, before moving money. Five wrong PINs lock it for 15 minutes; setting it again unlocks it.

### Moving money
Before a transfer, `POST /v1/transfers/quote` with the recipient and the amount returns the recipient's name, the fee and the total, for the customer to check before entering the PIN. It needs no key or PIN and moves nothing.

`POST /v1/transfers`, `POST /v1/withdrawals` and `POST /v1/payments/{id}/approve` need two headers:

| Header | Value |
|---|---|
| `Idempotency-Key` | 16 to 64 characters, new for each operation; reuse it to retry |
| `Transaction-PIN` | the customer's PIN |

- The same key with the same body returns the first answer, even if the first ended in a refusal such as `insufficient_funds`.
- The same key with a different body is `422 idempotency_key_reused`.
- The same key while the first request still runs is `409 idempotency_key_in_progress`; retry after a moment.
- A lost reply is safe to retry with the same key. A request without a key is refused with `idempotency_key_missing`.

Amounts are strings of whole dong (`"100000"`) with `currency: "VND"`.

### Reading
- `GET /v1/me`, `GET /v1/wallets/me/statement`, `GET /v1/transfers`, `GET /v1/transfers/{id}`, `GET /v1/withdrawals/{id}`, `GET /v1/wallets/me/deposit-reference`.
- Lists return newest first with `next_cursor`; pass it back as `cursor`. `limit` is 1 to 100, 20 by default.
- `GET /v1/me/export` returns everything held about the caller; `POST /v1/me/closure` closes an empty wallet.

### Deposits
`GET /v1/wallets/me/deposit-reference` gives the reference to write on a bank transfer. The money arrives once the bank has called back and the wallet has confirmed the transaction with the bank, usually within seconds.

### Payments to a merchant
A merchant creates a payment over gRPC and shows its ID to the customer, as a QR code or a link. The customer reads it with `GET /v1/payments/{id}` and approves it with `POST /v1/payments/{id}/approve` and their PIN, which holds the amount until the merchant captures or releases it.

### Staff
`/v1/admin/...` needs the `support`, `operator` or `admin` role, shown per operation in the contract: ledger accounts and their postings, settlement breaks, and freezing a wallet or lifting its freeze with a reason. Approving a correction needs a second operator and an `Idempotency-Key`.

### Errors
Every error is `application/problem+json` ([RFC 9457](https://www.rfc-editor.org/rfc/rfc9457)) with a stable `code`, a `request_id` and, for invalid input, the broken fields:

```json
{
  "type": "https://github.com/ndgkhoa/digital-wallet-api/blob/main/docs/error-codes.md#insufficient_funds",
  "title": "Insufficient funds",
  "status": 422,
  "code": "insufficient_funds",
  "request_id": "01a2a0c0-cc41-7dc7-8bec-17de8007891e"
}
```

Branch on `code`, never on `title` or `detail`.

### Compatibility
Within `/v1` the API only adds: new endpoints, optional request fields, response fields and enum values. Ignore response fields you do not know and treat an unknown enum value as "other"; see [versioning and compatibility](versioning-and-compatibility.md). Every code, its status and whether to retry is in [error codes](error-codes.md).

### Rate limits
Responses carry `RateLimit-Limit`, `RateLimit-Remaining` and `RateLimit-Reset`; a `429 rate_limited` carries `Retry-After`. Limits are per user for signed-in calls and per client IP otherwise; a customer may send 30 transfers a minute.

## gRPC at `:9090`, for merchants

Merchants call with a client certificate issued for them (mTLS, TLS 1.3); its identity names the merchant. `make certs` writes a local CA and a certificate for the sample merchant.

| Service | Calls |
|---|---|
| `wallet.v1.PaymentService` | `CreatePayment`, `GetPayment`, `CapturePayment` (in parts), `ReleasePayment`, `RefundPayment` (up to what was captured) |
| `wallet.v1.WebhookService` | `CreateWebhookEndpoint` (at most 5; the secret is shown once), `DisableWebhookEndpoint`, `ListWebhookDeliveries`, `RedeliverWebhook` |

Calls that move money take an `idempotency_key` with the same rules as REST. Errors carry a gRPC status and an `ErrorInfo` with the same `code` as REST. Server reflection is on outside production, so `grpcurl` can list and call everything locally.

## Webhooks to merchants

Each payment change (`payment.authorized`, `captured`, `released`, `expired`, `refunded`) is posted as JSON to every active endpoint, signed as [Standard Webhooks](https://www.standardwebhooks.com/) say: verify `webhook-signature` with the endpoint's secret over `webhook-id`, `webhook-timestamp` and the body, with any Standard Webhooks library. `webhook-id` stays the same on every retry, so drop ids you have seen. Answer 2xx to accept; anything else is retried for about 27 hours.

## Health at `:8081`

`/livez` (the process is up), `/readyz` (the database answers), `/metrics` (Prometheus) and `GET`/`PUT /loglevel`. Not exposed to clients.
