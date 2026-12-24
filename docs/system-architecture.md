# System architecture

What runs, what it talks to, and how a request moves through it. How the code inside each process is shaped is in [architecture and patterns](architecture-and-patterns.md); the accounts and entries are in [ledger design](ledger-design.md).

## Processes

One binary, `wallet`, started with a different command per role.

```
  customers, staff ──HTTPS/JSON──┐            merchants ──gRPC, mTLS──┐
                                 ▼                                    ▼
  ┌─ wallet serve ────────────────────────────────────────────────────────────┐
  │  :8080 public REST (Gin, OpenAPI)    :9090 PaymentService, WebhookService │
  │  :8081 health, readiness, metrics, log level                              │
  └───────┬───────────────────────┬──────────────────────────┬────────────────┘
          │ SQL, one transaction  │ rate limits              │ bank callbacks in
          ▼ per use case          ▼                          │ (signed, stored once)
  ┌─ PostgreSQL 18 ────────────┐ ┌─ Redis ─┐                 │
  │ ledger · wallets · jobs    │ └─────────┘          ┌─ partner bank ──────────┐
  │ (River) · audit · webhooks │                      │ (cmd/banksim locally)   │
  └───────┬────────────────────┘                      └──────────▲──────────────┘
          │ jobs, LISTEN/NOTIFY                                  │ HTTPS, idempotency key,
          ▼                                                      │ retries, circuit breaker
  ┌─ wallet worker ──────────────────────────────────────────────┴────────────┐
  │ River: deposits, withdrawals, payouts, hold expiry, reconciliation,       │
  │ webhooks to merchants · :8081 health and metrics                          │
  └───────────────────────────────────────────────────────────────────────────┘
```

| Command | Role | Scale |
|---|---|---|
| `wallet serve` | REST and gRPC APIs; takes bank callbacks | stateless; run several behind a load balancer |
| `wallet worker` | runs River jobs: bank calls, payouts, expiry, reconciliation, webhooks | several; River hands each job to one |
| `wallet migrate` | applies migrations as the owner role, once even when started together | one-off, before a release |
| `wallet reconcile`, `verify`, `seed`, `keygen`, `certs` | operator and local tasks | one-off |

The service never calls the bank inside a request: it records what must happen and a job does it, so a slow bank cannot hold a database transaction or a customer's request.

## Data

| Store | Holds | Why |
|---|---|---|
| PostgreSQL | everything that must survive: ledger, users, wallets, transfers, deposits, withdrawals, holds, settlement files and breaks, audit records, webhook endpoints and deliveries, idempotency keys, River jobs | one transaction covers a posting, its business row, its idempotency key and the job it starts |
| Redis | rate-limit counters | losing them only resets the limits; login limits fail closed |

The app connects as `wallet_app`, which can read and insert but not change the schema, the journal or the audit log. Migrations run as `wallet_owner`. See [security and data protection](security-and-data-protection.md).

## A transfer, end to end

```
client                wallet serve                                   Postgres
  │ POST /v1/transfers  │                                               │
  │ Idempotency-Key     │ validate against openapi.yaml                 │
  │ Transaction-PIN ───►│ rate limit (Redis) · check the PIN (argon2id) │
  │                     │ claim the key ─────────── short transaction ─►│
  │                     │ BEGIN ───────────────────────────────────────►│
  │                     │   lock sender, recipient and fee rows, ID order│
  │                     │   check statuses, balance, daily and monthly limits
  │                     │   post the entry · insert the transfer        │
  │                     │   insert transfer.completed (River)           │
  │                     │   finish the key with the transfer's ID       │
  │                     │ COMMIT ──────────────────────────────────────►│
  │◄── 201 + transfer ──│                                               │
```

A retry with the same key and body gets the first answer; a different body gets 422; a retry while the first still runs gets 409.

## Money with the bank

- **Deposit.** The customer pays the bank with their wallet's deposit reference. The bank calls back; the service checks the signature, stores the callback once and answers 204. A `deposit.reported` job asks the bank about the transaction and only then posts the deposit, to the wallet or to suspense.
- **Withdrawal.** The request moves the amount into `withdrawals_in_flight` at once and queues `withdrawal.requested`. The job sends the payout with the withdrawal's ID as the idempotency key. Timeouts and lost replies leave it `processing` and the job asks again; only a definite answer settles it or returns the money.
- **Reconciliation.** Each day's settlement file is matched against what the ledger booked; differences become breaks that operators resolve, with corrections approved by a second operator.

Timeouts, retries and what each failure leaves behind are in [timeouts and failure modes](timeouts-and-failure-modes.md).

## Observability

Every process logs JSON with request and trace IDs, exposes Prometheus metrics on `:8081`, and exports OpenTelemetry traces: a trace follows a request into its SQL, the jobs it queued and the bank calls they made. `make up-observability` runs the collector, Prometheus, Tempo, Loki and Grafana beside the stack. Alerts and their runbook entries: [service level objectives](service-level-objectives.md), [runbook](runbook.md).

## Not here

No hosted deployment, Kubernetes, message broker, multi-currency transfers or real bank integration; see [Limits](../README.md#limits) in the README.
