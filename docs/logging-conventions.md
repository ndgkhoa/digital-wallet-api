# Logging conventions

Logs answer "what happened to this request, job or bank call, and why". Counting things is the job of metrics; following one request across services is the job of traces. All three share the same IDs.

Based on [Stripe's canonical log lines](https://stripe.com/blog/canonical-log-lines), [wide events](https://posthog.com/docs/logs/best-practices), the [`log/slog` documentation](https://pkg.go.dev/log/slog), the [OWASP Logging Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html) and [OWASP ASVS V7](https://github.com/OWASP/ASVS/blob/master/4.0/en/0x15-V7-Error-Logging.md).

## Output
- `log/slog` with the JSON handler, to stdout. The collector, not the app, ships logs.
- Every line has `time` (UTC, RFC 3339 with nanoseconds), `level`, `msg`, and the base attributes `service`, `version`, `env`.
- Lines written inside a request or job also have `request_id`, `trace_id` and `span_id`, taken from the context by our handler in `platform/telemetry`. That is why every call uses the `*Context` methods.
- Production runs at `info`. The level is a `slog.LevelVar` that an operator can change through the admin port without a restart.

## One canonical line per unit of work

Each HTTP request, gRPC call, River job and outgoing bank call ends with exactly one summary line, written by middleware when it finishes, even after a panic. Code inside adds fields to it instead of writing its own lines.

| Unit | `msg` | Fields |
|---|---|---|
| HTTP request | `http request` | `http.request.method`, `http.route`, `http.response.status_code`, `duration_ms`, `user_id`, `client_ip`, `idempotency_key_hash`, `error.type` |
| gRPC call | `grpc call` | `rpc.method`, `rpc.grpc.status_code`, `duration_ms`, `client_service`, `error.type` |
| Job | `job finished` | `job.kind`, `job.id`, `job.attempt`, `duration_ms`, `outcome` (`succeeded`, `snoozed` while the bank is still processing, `retry`, `discarded`), `error.type` |
| `wallet reconcile`, per date | `reconciled` | `business_date`, `matched`, `breaks`, `opened`, `changed`, `cleared` |
| `wallet verify` | `invariants hold`, or `invariants broken` at `error` | `mismatched_accounts`, `unbalanced_entries`, `transfer_keys_without_transfer`, `transfers_without_key`, `withdrawal_keys_without_withdrawal`, `withdrawals_without_key`, `bank_totals` |
| Bank call | `bank call` | `bank.operation`, `bank.reference`, `http.response.status_code`, `duration_ms`, `outcome`, `error.type` |

Domain fields added along the way: `transfer_id`, `withdrawal_id`, `hold_id`, `wallet_id`, `amount_minor`, `currency`, `state_from`, `state_to`.

## Other lines that are allowed

| Event | Level |
|---|---|
| Start-up and shutdown, with the version and the redacted config | `info` |
| A state change of something long-lived: circuit breaker opened or closed, a worker stopped | `warn` when it hurts users, otherwise `info` |
| A recovered panic, with the stack | `error` |
| Detail for debugging a specific problem | `debug`, off in production |

Domain services and repositories do not log. They return errors, and the edge logs them once in the canonical line. A loop that may fail on every item (bank down, many jobs) logs the state change, not every failure.

## Levels

| Level | Meaning | Example |
|---|---|---|
| `error` | Someone must act; our code or our dependencies failed and users are affected | 5xx response, job discarded after the last attempt, ledger verify mismatch |
| `warn` | Not failing yet, but needs attention if it continues | Retry of a bank call, circuit breaker open, slow query above its budget |
| `info` | Normal, expected events worth keeping | Canonical lines, start and stop, a 4xx response |
| `debug` | Detail for a developer, off in production | Matching steps in reconciliation |

A client mistake (4xx, insufficient funds, wrong PIN) is `info` in the canonical line, never `error`. Every `error` line must lead to an alert or a ticket; if nobody would act on it, it is not an error.

## Keys and messages
- Keys are constants from `platform/telemetry/logkey`; raw string keys fail the linter. Where an [OpenTelemetry semantic convention](https://opentelemetry.io/docs/specs/semconv/) exists, the key uses its name (`http.route`, `error.type`); our own keys are `snake_case`.
- `error` holds `err.Error()`; `error.type` holds the stable domain code (`insufficient_funds`) or the Go type for unexpected errors. Dashboards and alerts use `error.type`, never the message text.
- `msg` is a constant, lowercase phrase naming the event. Values never go into the message.
- Durations are numbers in milliseconds under keys ending in `_ms`; amounts are minor units under `amount_minor` with `currency`.

## Sensitive data

Never logged, in any form: passwords, PINs, one-time passwords, access and refresh tokens, signing keys, webhook secrets, request and response bodies, full bank account or card numbers.

| Data | How it may appear |
|---|---|
| Phone number | Masked: `+8490*****67` |
| Bank account number | Last four digits |
| Idempotency key | SHA-256 hash, first 12 characters |
| User and wallet IDs | As is; they are internal UUIDs |
| Client IP | As is, from Gin's `ClientIP()` with trusted proxies set |

Redaction belongs to the type, so a caller cannot forget it: `identity.PhoneNumber` implements `slog.LogValuer`, and a bank account number exists in clear only inside the cipher, which keeps the last four digits for display. A final handler also replaces any attribute whose key is on a deny list (`password`, `pin`, `token`, `access_token`, `refresh_token`, `secret`, `authorization`). Handler tests log requests to a buffer and fail if the password, PIN or token they sent appears.

## Logs are not the audit trail
Who changed what for compliance goes to the `audit` table in the same transaction as the change. Logs can be sampled, rotated and deleted; the audit trail cannot.

## Enforced by tools
`sloglint` with `no-global: all`, `context: all`, `static-msg`, `msg-style: lowercased`, `no-raw-keys` and `forbidden-keys` for the reserved names (`time`, `level`, `msg`, `source`). `forbidigo` bans the `log` package and `fmt.Print*` outside `cmd`.
