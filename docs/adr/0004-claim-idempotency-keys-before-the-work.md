# 0004. Claim idempotency keys before the work

- Status: accepted
- Date: 2026-12-18

## Context
Clients retry when a reply is lost. A retry must not move money again, a retry that arrives while the first request still runs must be told so, and a crash between the two must not lock the key forever. The [IETF Idempotency-Key draft](https://datatracker.ietf.org/doc/draft-ietf-httpapi-idempotency-key-header/) asks for 409 while in progress and 422 for a reused key with a different body.

## Options
| Option | For | Against |
|---|---|---|
| Claim the key inside the money transaction | One transaction | A concurrent retry waits on the row lock and never sees 409 |
| Claim in a short transaction first, complete in the money transaction | 409 while in progress; result stored atomically with the money | Two transactions; claims left by a crash need an expiry |
| Cache responses in Redis | Fast | Not atomic with the money change; Redis loss replays requests |

## Decision
The key is claimed in its own short transaction with a lock expiry. The use case runs in a second transaction that also marks the key done with the result's ID. On failure a domain error is stored for replay and anything else releases the key.

## Consequences
- `platform/idempotency` stores IDs and error codes, never domain types; replay loads the stored result.
- An expired claim can be taken over by the next retry.
