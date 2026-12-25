# digital-wallet-api

![Go](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white&labelColor=black)
![Gin](https://img.shields.io/badge/Gin-OpenAPI-008ECF?logo=gin&logoColor=white&labelColor=black)
![PostgreSQL](https://img.shields.io/badge/PostgreSQL-18-4169E1?logo=postgresql&logoColor=white&labelColor=black)
![OpenTelemetry](https://img.shields.io/badge/OpenTelemetry-Traces-425CC7?logo=opentelemetry&logoColor=white&labelColor=black)
![Docker](https://img.shields.io/badge/Docker-Distroless-2496ED?logo=docker&logoColor=white&labelColor=black)
![Bruno](https://img.shields.io/badge/Bruno-API_tests-F4AA41?labelColor=black)

[![CI](https://github.com/ndgkhoa/digital-wallet-api/actions/workflows/ci.yml/badge.svg)](https://github.com/ndgkhoa/digital-wallet-api/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/ndgkhoa/digital-wallet-api?sort=semver&label=release&color=orange)](https://github.com/ndgkhoa/digital-wallet-api/releases)
[![License](https://img.shields.io/badge/License-MIT-blue)](./LICENSE)

**Double-entry digital wallet backend** in Go — wallets on an append-only ledger in Postgres, transfers that are safe to retry, deposits and withdrawals through a bank that may time out or call back twice, merchant payments with holds and refunds over gRPC, daily reconciliation, and tests that show no money is lost under load and crashes.

## Highlights

- **No money appears or disappears.** Every movement is one balanced, append-only journal entry; the database refuses an unbalanced or edited one, and `wallet verify` recomputes every balance.
- **Retries never move money twice.** Every money-moving call takes an `Idempotency-Key`; a lost reply is retried safely, and bank calls carry our key too.
- **Survives crashes and a lost bank.** Ten 10-minute chaos runs with 160 kills, Postgres restarts and bank outages: 577,529 acknowledged transfers, none lost or duplicated, every invariant held.
- **A slow bank never blocks a customer.** Requests record what must happen; River jobs call the bank, ask again after a timeout, and move money only on a definite answer.
- **Every difference with the bank is found.** Each day's settlement file is matched against the ledger; breaks are resolved by staff, and a correction needs a second operator.
- **Measured.** 100 transfers a second on a 4-vCPU runner at 36–73 ms p99, a merchant paid by everyone included ([benchmarks](docs/benchmarks.md)).

<details>
<summary>Everything it does</summary>

- **Contract first.** `api/openapi.yaml` generates a strict Gin server, and every request is checked against it. Errors are RFC 9457 problems with a stable `code`, and broken fields are named.
- **Identity and access.** Registration with consent, argon2id passwords, EdDSA access tokens with rotating refresh tokens, roles per operation, Redis rate limits, a transaction PIN with lockout, data export and account closure.
- **Transfers.** Fees and daily and monthly limits in business time; `transfer.completed` is recorded with River in the same transaction.
- **Deposits.** Each wallet has a reference to write on a bank transfer. The bank's signed callback is stored once and answered at once; a job asks the bank before crediting, and money it cannot match goes to suspense. The bank client has timeouts, retries only with an idempotency key, and a circuit breaker.
- **Withdrawals.** The amount is held in `withdrawals_in_flight` at once; a job pays it out, asks again after a timeout instead of failing, and settles or returns the money only on a definite answer. Account numbers are encrypted with AES-256-GCM.
- **Merchant payments over gRPC.** Merchants call `wallet.v1.PaymentService` with a client certificate; the customer approves with their PIN in the REST API before any money is held; the merchant captures in parts, releases the rest and refunds up to what was captured. A merchant's wallet has sixteen receipt accounts, so many customers can pay it at once.
- **Webhooks.** Merchants receive payment events at HTTPS endpoints, signed as Standard Webhooks, retried for about a day and redeliverable; private addresses are refused after DNS resolution.
- **Reconciliation.** Settlement files are matched in tiers (bank ID and amount, bank ID alone, amount within a day); every difference is a break with an owner, and every action is audited.
- **Audit.** Logins, refused passwords, PIN changes and lockouts, closures and operator actions, with the client's IP and user agent.
- **Observable.** Traces follow a request into its SQL, the jobs it queued and the bank calls they made. RED metrics for HTTP and gRPC, business counters, burn-rate alerts tested with `promtool`, and a runbook entry per alert.
- **Operable.** Readiness follows the database, log level changes without a restart, SIGTERM drains requests, `make backup` and `make restore` move the database, and a weekly job proves a restore.

</details>

## Stack

- **Runtime:** Go 1.27 · Gin · oapi-codegen · gRPC · protovalidate · one static binary
- **Data:** PostgreSQL 18 · pgx · sqlc · goose
- **Jobs and cache:** River (Postgres job queue) · Redis (rate limits)
- **Observability:** slog · OpenTelemetry · Prometheus
- **Testing:** testify · Testcontainers · goleak · Bruno · k6
- **Ops:** Docker (distroless) · Docker Compose · GitHub Actions · Dependabot · release-please · cosign
- **Dev tooling:** golangci-lint · govulncheck · buf · Spectral · oasdiff · squawk · hadolint · actionlint · zizmor · gitleaks · Trivy · commitlint · lefthook

## Architecture

```
  customers, staff ──REST──┐                    merchants ──gRPC, mTLS──┐
                           ▼                                            ▼
  ┌─ wallet serve ──────────────────────────────────────────────────────────┐
  │  validate · authenticate · one transaction per use case                 │
  └──────────────┬──────────────────────────────────────────────────────────┘
                 │ ledger, rows, idempotency key and job      ▲ bank callbacks,
                 ▼ committed together                         │ stored once
  ┌─ PostgreSQL ──────────────────────┐      ┌─ partner bank ─┴───────────┐
  │ journal · wallets · River jobs    │      │ (simulated locally)        │
  └──────────────┬────────────────────┘      └────────────────────────────┘
                 │ jobs                                       ▲ payouts, lookups
                 ▼                                            │ with our key
  ┌─ wallet worker ───────────────────────────────────────────┴─────────────┐
  │ deposits · payouts · hold expiry · reconciliation · merchant webhooks   │
  └─────────────────────────────────────────────────────────────────────────┘
```

- **One binary, several roles.** `wallet serve` answers REST and gRPC; `wallet worker` runs jobs; both scale out. Redis holds only rate-limit counters.
- **The transaction is the outbox.** A posting, its business row, the idempotency key's result and the job it starts commit together, so a crash never leaves one without the others.

## Money flow

| Flow | Debit | Credit |
|---|---|---|
| Deposit | `bank_settlement` | customer wallet, or `suspense` |
| Transfer | sender wallet | recipient wallet, and `fee_revenue` |
| Withdrawal | customer wallet | `withdrawals_in_flight` |
| Withdrawal settled | `withdrawals_in_flight` | `bank_settlement` |
| Withdrawal refused | `withdrawals_in_flight` | customer wallet |
| Payment approved | customer wallet | `holds` |
| Payment captured | `holds` | merchant receipt account |
| Payment refunded | merchant wallet | customer wallet |

Every row is one balanced, append-only journal entry. The chart of accounts and every flow are in the [ledger design](docs/ledger-design.md).

## Getting started

```bash
# prerequisites: Go 1.27+, Docker, Node.js 24
make setup      # Git hooks
make up         # local certificates, Postgres, Redis, migrations, the service, the worker and a simulated bank
make seed       # sample customers and one user per staff role
make test-e2e   # Bruno collection against the stack
make down
```

| Port | Serves |
|---|---|
| `:8080` | Public REST API |
| `:8081` | Health, readiness, metrics and log level |
| `:9090` | Payments and webhooks gRPC, mTLS |
| `:8090` | Simulated bank |
| `:3000` | Grafana, with the Wallet overview dashboard and no login locally (`make up-observability`) |
| `:9091` | Prometheus (`make up-observability`) |

- `make up-observability` instead of `make up` also starts the collector, Prometheus, Tempo, Loki and Grafana.
- The `payments/` requests in Bruno call gRPC with the seeded merchant's certificate from `make certs`; add `deploy/certs/ca.pem` as a custom CA in Bruno's preferences first. The `bru` CLI cannot call gRPC, so `make test-e2e` leaves them out with `--exclude-tags=grpc,needs-grpc` (the approval step needs a payment, so it goes with them) and Go tests cover the gRPC API end to end.
- Configuration is read from `WALLET_*` environment variables: every one is in [configuration](docs/configuration.md), and [.env.example](.env.example) has what a local run needs.

## Project structure

```
api/          the public OpenAPI contract and the internal gRPC protos
cmd/          the wallet binary and the simulated bank
internal/     domains, adapters and platform packages
migrations/   SQL migrations, embedded in the binary
bruno/        API collection with tests
deploy/       Dockerfile, Compose files, Postgres roles, Prometheus rules, Grafana
test/         k6 load scenarios, the chaos run, the upgrade test and two lint checks
docs/         standards, conventions and decisions
```

Package by package, in [project layout](docs/code-standards.md#project-layout).

## Testing

```bash
make check                                   # linters, tests with the race detector against real Postgres, govulncheck, gitleaks
make test-short                              # tests that need no containers
make test-e2e                                # Bruno collection against make up
make load-up && make load LOAD_SCENARIO=hot-account LOAD_RATE=100
make chaos CHAOS_SECONDS=600                 # kills, restarts and a lost bank under load, then every invariant
```

The test strategy, the money scenarios each test proves and the nine gates every pull request passes are in [quality assurance](docs/quality-assurance.md). Chaos and fuzzing run every night.

## Performance

On a GitHub-hosted runner (4 vCPU, 16 GB): the service, worker, Postgres, Redis, the bank simulator and k6 share one machine. Reproduce with the `load` workflow or `make load-up && make load`.

| Scenario at 100 a second, 10 minutes | Requests | Failed | p50 | p99 |
|---|---|---|---|---|
| Transfers between random customers | 60,001 | 0 | 15 ms | 73 ms |
| Everyone pays one merchant | 60,001 | 0 | 16 ms | 36 ms |
| Spike to 300 a second for a minute, after recovery | 43,927 | 0 | 8.9 ms | 27 ms |
| Withdrawals beside deposits called back twice and late | 12,001 | 0 | 13 ms | 23 ms |

Runners differ, so treat the numbers as an order of magnitude; every run, and why not 200 a second, is in [benchmarks](docs/benchmarks.md).

## Limits

- It has not been used in production, and talks to a simulated bank.
- One currency (VND) and one Postgres; jobs share its capacity.
- A single customer wallet receiving many payments at once queues on its row; only merchants are spread.
- No hosted deployment, admin UI or real bank integration.

## Documentation

| For | Docs |
|---|---|
| Clients | [API guide](docs/api-guide.md) · [error codes](docs/error-codes.md) · [versioning and compatibility](docs/versioning-and-compatibility.md) |
| Everyone | [system architecture](docs/system-architecture.md) · [ledger design](docs/ledger-design.md) · [business rules](docs/business-rules.md) · [decisions](docs/adr) |
| Operators | [configuration](docs/configuration.md) · [service level objectives](docs/service-level-objectives.md) · [runbook](docs/runbook.md) · [timeouts and failure modes](docs/timeouts-and-failure-modes.md) · [security and data protection](docs/security-and-data-protection.md) · [benchmarks](docs/benchmarks.md) · [incidents](docs/incidents) |
| Contributors | [contributing](CONTRIBUTING.md) · [code standards](docs/code-standards.md) · [architecture and patterns](docs/architecture-and-patterns.md) · [tech stack](docs/tech-stack.md) · [testing conventions](docs/testing-conventions.md) · [quality assurance](docs/quality-assurance.md) · [review checklist](docs/code-review-checklist.md) |
| Security reports | [SECURITY.md](SECURITY.md) |

## License

[MIT](LICENSE) © 2026 ndgkhoa
