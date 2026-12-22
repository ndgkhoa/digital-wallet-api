# digital-wallet-api

![Go](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white&labelColor=black)
![Gin](https://img.shields.io/badge/Gin-OpenAPI-008ECF?logo=gin&logoColor=white&labelColor=black)
![PostgreSQL](https://img.shields.io/badge/PostgreSQL-18-4169E1?logo=postgresql&logoColor=white&labelColor=black)
![OpenTelemetry](https://img.shields.io/badge/OpenTelemetry-Traces-425CC7?logo=opentelemetry&logoColor=white&labelColor=black)
![Docker](https://img.shields.io/badge/Docker-Distroless-2496ED?logo=docker&logoColor=white&labelColor=black)
![Bruno](https://img.shields.io/badge/Bruno-API_tests-F4AA41?labelColor=black)

[![CI](https://github.com/ndgkhoa/digital-wallet-api/actions/workflows/ci.yml/badge.svg)](https://github.com/ndgkhoa/digital-wallet-api/actions/workflows/ci.yml)
[![License](https://img.shields.io/badge/License-MIT-blue)](./LICENSE)

**Double-entry digital wallet backend** in Go — wallets on an append-only ledger in Postgres, transfers that are safe to retry, deposits and withdrawals through a bank that may time out or call back twice, holds and refunds, daily reconciliation, and tests that show no money is lost under load and crashes.

> **Status:** early development. The service skeleton, contracts, tooling and CI are in place; the ledger and money flows are being built. The [roadmap](plans/261218-0938-digital-wallet-api/plan.md) lists every step.

## What works today

- **Contract first.** `api/openapi.yaml` generates a strict Gin server, and every request is checked against it. Errors are RFC 9457 problems with a stable `code`, and broken fields are named.
- **Safe database access.** Transactions retry as a whole on serialization failures and deadlocks. The app connects as a role that cannot change the schema; migrations run once even when instances start together.
- **Operable.** One JSON log line per request with request and trace IDs, secrets redacted. Prometheus metrics, readiness that follows the database, and log level changes without a restart.
- **Stops cleanly.** On SIGTERM, requests in flight finish before the process exits.
- **Double-entry ledger.** Every movement of money is a balanced, append-only journal entry; balances carry a version and the balance after each posting.
- **Identity and access.** Registration with consent, argon2id passwords, EdDSA access tokens with rotating refresh tokens, roles per operation, Redis rate limits, a transaction PIN with lockout, data export and account closure.
- **Transfers.** Send money with fees and daily and monthly limits in business time; `Idempotency-Key` replays the first answer; `transfer.completed` is recorded with River in the same transaction and run by `wallet worker`.
- **Deposits.** Each wallet gets a reference to write on a bank transfer. The bank's signed callback is stored once and answered at once; a worker job asks the bank before crediting, and money it cannot match goes to suspense. The bank client has timeouts, retries only with an idempotency key, and a circuit breaker.
- **Withdrawals.** The amount is held in `withdrawals_in_flight` at once; a worker pays it out of any transaction, asks again after a timeout instead of failing, and settles or returns the money only on a definite answer. Account numbers are encrypted with AES-256-GCM.
- **Holds and refunds over gRPC.** Internal merchant services call `wallet.v1.PaymentService` with a client certificate to ask for a payment, which the customer approves with their PIN in the REST API before any money is held; the merchant then captures it in parts, releases the rest, and refunds up to what was captured. Unapproved payments and expired holds are ended by a job. The contract is checked by `buf lint` and `buf breaking`.
- **Daily reconciliation.** Each finished day's settlement file, from the bank or an operator, is matched against deposits and settled withdrawals in tiers: bank ID and amount, bank ID alone, then amount within a day. Every difference is a break that staff assign and resolve through `/v1/admin/settlement-breaks`; a correction that moves money posts only after a second operator approves it, and every action is audited. An hourly job also checks every balance against its postings.
- **Measured.** k6 at 200 transfers a second for 10 minutes: p99 17 ms on a Linux runner ([benchmarks](docs/benchmarks.md)).

## Stack

- **Runtime:** Go 1.27 · Gin · oapi-codegen · one static binary
- **Data:** PostgreSQL 18 · pgx · goose
- **Jobs and cache:** River (Postgres job queue) · Redis (rate limits)
- **Observability:** slog · OpenTelemetry · Prometheus
- **Testing:** testify · Testcontainers · goleak · Bruno · k6
- **Ops:** Docker (distroless) · Docker Compose · GitHub Actions · Dependabot
- **Dev tooling:** golangci-lint · govulncheck · Spectral · oasdiff · squawk · hadolint · actionlint · zizmor · gitleaks · Trivy · commitlint · lefthook

## Getting started

```bash
# prerequisites: Go 1.27+, Docker, Node.js 24
make setup      # Git hooks
make up         # local certificates, Postgres, Redis, migrations, the service, the worker and a simulated bank
make seed       # sample customers and one user per staff role
make test-e2e   # Bruno collection against the stack
make down
```

- **Public API** `:8080` · **Health, readiness, metrics and log level** `:8081` · **Payments gRPC, mTLS** `:9090` · **Simulated bank** `:8090`
- The `payments/` requests in Bruno call gRPC with the seeded merchant's certificate from `make certs`; add `deploy/certs/ca.pem` as a custom CA in Bruno's preferences first. The `bru` CLI cannot call gRPC, so `make test-e2e` leaves them out with `--exclude-tags=grpc` (the approval step goes with them, as it needs a payment) and Go tests cover the gRPC API end to end.
- Configuration is read from `WALLET_*` environment variables: every one is in [configuration](docs/configuration.md), and [.env.example](.env.example) has what a local run needs.

## Project structure

```
api/            openapi.yaml, the public contract · proto/, the internal gRPC contract
cmd/wallet/     command line — serve · worker · migrate · reconcile · seed · keygen · certs · healthcheck
cmd/banksim/    simulated bank for local runs and tests
internal/       domains: ledger · identity · transfer · funding · hold · reconcile · audit · limits · idempotency · money
                adapters: httpapi · grpcapi · jobs (River) · bank (bank client) · banksim · app (wiring)
                platform: postgres · httpserver · telemetry · ratelimit · redis · clock · ids · testkit
migrations/     SQL migrations, embedded in the binary
bruno/          API collection with tests
deploy/         Dockerfile · Compose files (stack, load test) · Postgres roles
test/load/      k6 load tests
docs/           standards, conventions and decisions
```

## Testing

```bash
make check       # linters, tests with the race detector against real Postgres, govulncheck
make test-short  # tests that need no containers
```

Every pull request passes nine gates: commit messages, Go lint, contract lint and breaking-change check, SQL lint, repository lint, tests, end-to-end with Bruno, security scans, and a multi-arch image scanned by Trivy.

## Documentation

| Doc | Purpose |
|-----|---------|
| [code-standards.md](docs/code-standards.md) | Layout, naming, Go, SQL, API, commits |
| [architecture-and-patterns.md](docs/architecture-and-patterns.md) | Layers and the patterns each domain uses |
| [business-rules.md](docs/business-rules.md) | Business time, amounts, fees, limits |
| [error-codes.md](docs/error-codes.md) | Every error the API returns |
| [security-and-data-protection.md](docs/security-and-data-protection.md) | Threat model, database roles, personal data |
| [quality-assurance.md](docs/quality-assurance.md) | Test strategy, CI gates, release checklist |
| [adr/](docs/adr) | Architecture decisions |
| [CONTRIBUTING.md](CONTRIBUTING.md) | Set up, checks, pull requests |
| [SECURITY.md](SECURITY.md) | Report a vulnerability, what is in scope |

## License

[MIT](LICENSE) © 2026 ndgkhoa
