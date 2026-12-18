---
phase: 1
title: "Repository, tooling and CI"
status: completed
priority: P1
dependencies: []
---

# Phase 01: Repository, tooling and CI

## Overview
An empty service that starts, stops cleanly and passes every gate. Later phases only add code; the rules and pipelines exist from day one.

## Requirements
- `cmd/wallet serve|worker|migrate` with cobra; config from environment through caarlos0/env, validated at start-up; `.env.example`.
- `internal/platform`: Postgres pool and transaction helper with retry on `40001` and `40P01`, Redis client, slog JSON logger with redaction, OpenTelemetry and Prometheus setup, HTTP server (Gin, timeouts, trusted proxies, graceful shutdown), clock, UUIDv7.
- `/livez`, `/readyz` (Postgres and migration version; Redis is not part of it) and `/metrics` on a separate admin port.
- HTTP middleware: request ID, body and header limits, request deadline, recovery, canonical log line, problem responses with the codes in `docs/error-codes.md`.
- Database roles `wallet_owner`, `wallet_app`, `wallet_readonly` created by the compose init script and granted by migrations; a test proves `wallet_app` cannot change journal or audit rows.
- `wallet seed` command skeleton, extended by each later phase; `time/tzdata` embedded and `platform/clock` with business day and month.
- `.editorconfig`; `.gitattributes` with `linguist-generated=true` for generated code.
- ADRs in `docs/adr/` for the decisions already made: double-entry ledger in Postgres, Gin with the oapi-codegen strict server, no DI container, idempotency claimed before the work.
- Empty `api/openapi.yaml` with the problem+json schema; oapi-codegen strict Gin generation; request validation middleware.
- goose with embedded migrations and the Postgres session locker; River schema added as goose migrations.
- `deploy/Dockerfile` (distroless, non-root, static binary) and `deploy/compose.yaml` (Postgres 18, Redis 8, the app).
- `Makefile`: `setup`, `generate`, `lint`, `test`, `e2e`, `check`, `up`, `down`, `migrate`. Every tool pinned.
- Lint configs: `.golangci.yml`, `.squawk.toml`, `vacuum-ruleset.yaml`, `buf.yaml`, `.hadolint.yaml`, `.typos.toml`, `.gitleaks.toml`, `.commitlint.yaml`, `lefthook.yml`.
- GitHub: CI workflow with every gate in `docs/quality-assurance.md`, Dependabot (gomod, actions, docker), PR template, issue forms, CODEOWNERS, `CONTRIBUTING.md`, `SECURITY.md`, `LICENSE`.
- Repository settings: `main` and `develop` protected with required checks; private vulnerability reporting on.

## Moved to the phase that first needs it
Built now, these would be code with no caller. Each moves to the phase where it gets one:
- Redis client and rate limits → phase 03.
- `wallet seed` → phase 03, with the first users and wallets.
- `wallet worker`, the River client and River's schema as goose migrations → phase 04, with the first job.
- sqlc configuration, `sqlc vet` and `sqlc diff`, and the depguard rule that keeps `store` inside `repository.go` → phase 02, with the first queries.
- `buf.yaml` and the buf checks → phase 06, with the first proto.
- release-please → phase 10, with the release workflow, so no release pull request opens before there is something to release.

## Implementation steps
1. `go mod init github.com/ndgkhoa/digital-wallet-api`, Go 1.27, tools as `tool` lines in `go.mod`.
2. Platform packages, tested against Postgres and Redis in testcontainers.
3. App wiring and shutdown order: HTTP stops accepting, in-flight requests finish, workers stop, pools close.
4. Lint configuration; fix everything the linters report on the skeleton.
5. Dockerfile, compose and Makefile; `make up`, then `/readyz` answers.
6. CI and release-please workflows. The release job is only exercised in phase 10.
7. Bruno collection skeleton with `local` and `ci` environments and a health request.

## Success criteria
- [ ] `make check` and every CI job green on a pull request.
- [x] SIGTERM during a slow request finishes it and exits 0.
- [x] Two instances starting at once migrate only once.
- [x] `/readyz` fails while Postgres is stopped and recovers after. The Redis half moves to phase 03 with Redis.

## Risks
- Many linters slow early work: start strict, and record each disabled rule with its reason in `.golangci.yml`.
