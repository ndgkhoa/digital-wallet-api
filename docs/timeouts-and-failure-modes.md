# Timeouts and failure modes

Every call that leaves the process has a deadline, a retry rule and a defined behaviour when the other side is down. Values are starting points, *config* with these defaults, and tuned with the load tests. Code never hard-codes them.

## Inbound

| Setting | Default |
|---|---|
| HTTP `ReadHeaderTimeout` / `ReadTimeout` / `WriteTimeout` / `IdleTimeout` | 5 s / 10 s / 15 s / 120 s |
| HTTP `MaxHeaderBytes` / body limit | 8 KiB / 64 KiB |
| Deadline of one HTTP request or gRPC call | 10 s, set by middleware on the context |
| gRPC call without a client deadline | given the request deadline, 10 s |
| Graceful shutdown | 25 s: stop accepting, finish requests, stop workers, close pools |

## Outbound

| Dependency | Timeouts | Retry | Circuit breaker |
|---|---|---|---|
| Postgres (app role) | connect 5 s, `statement_timeout` 5 s, `lock_timeout` 2 s, `idle_in_transaction_session_timeout` 10 s | whole transaction on `40001`, `40P01`; 3 attempts, 10–100 ms jitter | no |
| Postgres (reports, reconcile) | `statement_timeout` 60 s; a reconciliation run also waits up to 60 s (`lock_timeout`) for another run of its date | no | no |
| Redis | dial 2 s, read and write 500 ms, pool wait 1 s | no | no |
| Bank API | connect 3 s, 10 s per attempt | 3 attempts, exponential backoff 200 ms–2 s with jitter, only for calls that carry our idempotency key; never on 4xx | opens after 5 failures in a row or 50% of 20 calls in 30 s; half-open after 30 s |
| Withdrawal jobs (`withdrawal.requested`, `withdrawal.reported`) | 60 s: one status query and one payout with its retries | no answer: River backoff for 25 attempts; bank still processing: asked again every 30 s; a job of a killed worker runs again after 2 min | shares the bank breaker |
| Deposit confirmation job | 30 s | River backoff for 25 attempts, about three weeks, until the bank answers; cancelled at once if the bank has no such deposit | shares the bank breaker |
| Reconciliation job (`reconciliation.due`) | 100 s, below the 2 min rescue of a killed worker's job: the ledger check, the file download and the day's run | periodic every hour and once at start; a bank with no file yet is tried the next hour; other errors take River's backoff | shares the bank breaker |
| Hold expiry job (`hold.expired`) | the job default | periodic every minute and once at start; a full batch of 100 runs again after a second | no |
| Bank callback endpoint | the request timeout | none: the bank resends; a repeat is stored once | no |
| Outgoing webhooks (`webhook.requested`) | 5 s per post, no redirects; the job 15 s | the Svix schedule after the first try: 5 s, 5 min, 30 min, 2 h, 5 h, 10 h, 10 h, about 27 hours; then the delivery is `failed` and the merchant may redeliver it | none: each delivery backs off on its own, so a dead endpoint costs one post per step and blocks no one |
| River job (any kind) | per kind, default 30 s | `MaxAttempts` per kind, default 10 | no |

## When something is down

| Down | Effect | Why |
|---|---|---|
| Postgres | `/readyz` fails; API returns 503 `service_unavailable`; workers pause and retry | Nothing can be correct without the ledger |
| Redis | Login, token refresh, password re-confirmation and transfer quote routes **fail closed** (503); every other route **fails open** and skips the rate limit (PIN attempts are counted in Postgres, not Redis). `/readyz` stays green; `wallet_ratelimit_bypassed_total` counts bypasses and RateLimitBypassed opens a ticket | Redis only holds rate limits. Brute force on credentials must stay blocked; money is protected by Postgres (limits, idempotency, locks), not Redis |
| Bank | Withdrawals are accepted and stay `processing`; the breaker stops calls; status checks resume when it closes | A slow bank must not lose or duplicate money |
| A merchant's webhook URL | Deliveries queue and retry; other merchants are unaffected | One bad receiver must not block others |
| Telemetry collector | Exporters drop data after their queue fills; requests are unaffected | Observability never takes the service down |

## Readiness and liveness
- `/livez`: the process is running. No dependency checks. The container health check uses it, so a database outage never restarts healthy containers.
- `/readyz`: Postgres answers and the schema is at the expected migration version. Redis and the bank are not part of it, for the reasons above.

## Rules
- No retry inside a retry: only one layer retries a given call.
- No network call inside a database transaction.
- Every retry is logged at `warn` on the canonical line of its unit of work and counted in a metric.
