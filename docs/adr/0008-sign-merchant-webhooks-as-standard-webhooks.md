# 0008. Sign merchant webhooks as Standard Webhooks

- Status: accepted
- Date: 2026-12-22

## Context
Merchants learn about payment changes at their own HTTPS endpoints. They must be able to tell our calls from forgeries and replays, drop repeats, and verify with tools they already have.

## Options
| Option | For | Against |
|---|---|---|
| Our own HMAC header | Simple | Every merchant writes and tests its own verifier |
| A provider's scheme (Stripe-style signature header) | Familiar | Tied to that provider's libraries |
| Standard Webhooks (`webhook-id`, `webhook-timestamp`, `webhook-signature`) | Open specification with libraries in many languages; Svix and others use it | Fewer merchants know it by name |

## Decision
Standard Webhooks with the reference Go library. Retries follow Svix's schedule (5 s, 5 min, 30 min, 2 h, 5 h, 10 h, 10 h); the delivery ID is the `webhook-id` on every attempt.

## Consequences
- Merchants verify with any Standard Webhooks library and drop repeated `webhook-id`s.
- Secrets are shown once and stored sealed; changing one means disabling the endpoint and creating a new one.
- The sender refuses private and loopback addresses after DNS resolution, and follows no redirects.
