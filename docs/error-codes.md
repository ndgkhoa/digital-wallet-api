# Error codes

Every error the API can return. HTTP responses are [RFC 9457](https://www.rfc-editor.org/rfc/rfc9457) problems; gRPC responses carry the same `code` in an `ErrorInfo` detail. A code is never renamed or reused once released.

```json
{
  "type": "https://github.com/ndgkhoa/digital-wallet-api/blob/main/docs/error-codes.md#validation_failed",
  "title": "Validation failed",
  "status": 400,
  "code": "validation_failed",
  "detail": "The request does not match the API contract.",
  "request_id": "0193f2c4-7b1e-7cc2-9a51-3b0e8f1d2a77",
  "errors": [{ "field": "amount", "code": "pattern" }]
}
```

- `title` and `detail` are English and meant for developers. Apps show their own text, in Vietnamese or any language, chosen by `code`; the API does not translate.
- `errors` appears only on `validation_failed`. A field's `code` is the schema keyword it breaks, in snake case (`required`, `pattern`, `min_length`, `max_length`, `minimum`, `maximum`, `enum`, `format`), `unknown` for a field the schema does not know, `too_simple` or `too_common` for a PIN or password, and `invalid` otherwise.
- **Retry** says what a client may do: *same key* means retry with the same `Idempotency-Key`; *no* means the request will fail again unchanged.

## Request and access

| Code | HTTP | gRPC | Retry | Meaning |
|---|---|---|---|---|
| `validation_failed` | 400 | `INVALID_ARGUMENT` | no | The body, query or headers break the schema |
| `idempotency_key_missing` | 400 | `INVALID_ARGUMENT` | no | A money-moving request has no `Idempotency-Key` |
| `unauthenticated` | 401 | `UNAUTHENTICATED` | after login | No token, a token that is invalid or expired, or a refresh token that is unknown, used or revoked, or a token of a closed account |
| `forbidden` | 403 | `PERMISSION_DENIED` | no | The role may not do this |
| `not_found` | 404 | `NOT_FOUND` | no | Missing, or owned by someone else |
| `payload_too_large` | 413 | `RESOURCE_EXHAUSTED` | no | Body above the size limit |
| `unsupported_media_type` | 415 | `INVALID_ARGUMENT` | no | Not `application/json` |
| `rate_limited` | 429 | `RESOURCE_EXHAUSTED` | after `Retry-After` | Too many requests |

## Identity

| Code | HTTP | gRPC | Retry | Meaning |
|---|---|---|---|---|
| `invalid_credentials` | 401 | `UNAUTHENTICATED` | with the right password | Wrong phone number or password; the two cases are not told apart |
| `phone_number_taken` | 409 | `ALREADY_EXISTS` | no | Another user registered this phone number |
| `balance_not_zero` | 422 | `FAILED_PRECONDITION` | after emptying the wallet and once nothing is on its way | An account cannot close with money in its wallet, a withdrawal the bank has not answered, or a payment still held |
| `password_incorrect` | 422 | `FAILED_PRECONDITION` | with the right password | A signed-in user confirmed an action with the wrong password |
| `privacy_policy_outdated` | 422 | `FAILED_PRECONDITION` | after accepting the current policy | The client sent an old privacy policy version |

Every 401 carries `WWW-Authenticate: Bearer`.

## Idempotency

| Code | HTTP | gRPC | Retry | Meaning |
|---|---|---|---|---|
| `idempotency_key_in_progress` | 409 | `ABORTED` | same key, later | The first request with this key has not finished |
| `idempotency_key_reused` | 422 | `FAILED_PRECONDITION` | no | The key was used with a different body |

## Money

| Code | HTTP | gRPC | Retry | Meaning |
|---|---|---|---|---|
| `insufficient_funds` | 422 | `FAILED_PRECONDITION` | no | Available balance below amount plus fee |
| `limit_exceeded` | 422 | `FAILED_PRECONDITION` | no | Per transaction, daily or monthly limit |
| `currency_not_supported` | 422 | `INVALID_ARGUMENT` | no | Only VND is enabled |
| `amount_out_of_range` | 422 | `INVALID_ARGUMENT` | no | Zero, negative or above the maximum |
| `recipient_not_found` | 422 | `FAILED_PRECONDITION` | no | No open wallet has this phone number or wallet ID |
| `same_wallet` | 422 | `INVALID_ARGUMENT` | no | Sender and receiver are the same wallet |
| `wallet_frozen` | 422 | `FAILED_PRECONDITION` | no | An operator froze the wallet |
| `invalid_state` | 409 | `FAILED_PRECONDITION` | no | The resource is in a state that does not allow this, such as capturing a released hold, approving a payment twice or too late, freezing a wallet that is not active, or changing a resolved settlement break |
| `capture_exceeds_hold` | — | `FAILED_PRECONDITION` | no | A capture is more than what the payment still holds |
| `refund_exceeds_capture` | 422 | `FAILED_PRECONDITION` | no | Refunds would exceed the captured amount |

## Reconciliation

| Code | HTTP | gRPC | Retry | Meaning |
|---|---|---|---|---|
| `second_operator_required` | 403 | — | by another operator | The operator who proposed a correction tried to approve or reject it |

## Webhooks

| Code | HTTP | gRPC | Retry | Meaning |
|---|---|---|---|---|
| `webhook_endpoint_limit` | — | `FAILED_PRECONDITION` | after disabling one | The merchant already has 5 active webhook endpoints |

## PIN

| Code | HTTP | gRPC | Retry | Meaning |
|---|---|---|---|---|
| `pin_required` | 400 | `INVALID_ARGUMENT` | no | The request needs the PIN header |
| `pin_not_set` | 422 | `FAILED_PRECONDITION` | after setting a PIN | The user has no transaction PIN yet |
| `pin_incorrect` | 422 | `FAILED_PRECONDITION` | with the right PIN | Wrong PIN; `attempts_left` is included |
| `pin_locked` | 423 | `FAILED_PRECONDITION` | after `Retry-After`; with no `Retry-After`, after setting a new PIN | Five wrong PINs lock it for 15 minutes; three such locks in a row block it until the owner sets it again with the password |

## Server

| Code | HTTP | gRPC | Retry | Meaning |
|---|---|---|---|---|
| `service_unavailable` | 503 | `UNAVAILABLE` | same key, with backoff | A dependency is down; nothing was changed |
| `internal_error` | 500 | `INTERNAL` | same key, with backoff | A bug; only `request_id` is returned |

A withdrawal never fails because the bank is slow: it is accepted as `pending` (202), moves to `processing` and settles later.

## Rules
- The mapping lives in one table in `httpapi` and one in `grpcapi`, generated from the domain errors. A test checks every `Err*` in the domain has a row and every code here appears in `openapi.yaml`.
- A new code needs a row here, in `openapi.yaml`, and a Bruno or e2e test that triggers it.
