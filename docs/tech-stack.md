# Tech stack

Versions were checked on 2026-12-18. Usage rules come from each project's own documentation, linked in the last column. Dependabot proposes updates.

## Runtime

| Concern | Choice | Version |
|---|---|---|
| Language | Go | 1.27 |
| Database | PostgreSQL | 18 (19.0 is too new for a first release) |
| Rate limits | Redis | 8 |

## Libraries

| Concern | Library | Version | Docs |
|---|---|---|---|
| HTTP | gin-gonic/gin | v1.12 | [gin-gonic.com](https://gin-gonic.com/en/docs/) |
| HTTP contract | oapi-codegen (strict Gin server), gin-middleware, kin-openapi | v2.9, v1.2.1, v0.154 | [README](https://github.com/oapi-codegen/oapi-codegen) |
| Internal API | grpc-go, buf, protovalidate | v1.86, v1.76, v1.4 | [buf.build](https://buf.build/docs/) |
| Database driver | jackc/pgx | v5.13 | [pkg.go.dev](https://pkg.go.dev/github.com/jackc/pgx/v5) |
| Queries | sqlc | v1.31 | [docs.sqlc.dev](https://docs.sqlc.dev/) |
| Migrations | pressly/goose | v3.30 | [README](https://github.com/pressly/goose) |
| Bank calls | sony/gobreaker (circuit breaker), cenkalti/backoff (retries with jitter) | v2.4, v5.0 | [gobreaker](https://github.com/sony/gobreaker), [backoff](https://github.com/cenkalti/backoff) |
| Background jobs | riverqueue/river | v0.51 | [riverqueue.com](https://riverqueue.com/docs) |
| Rate limits | redis/go-redis, go-redis/redis_rate | v9.24, v10 | [redis.uptrace.dev](https://redis.uptrace.dev/) |
| Auth tokens | golang-jwt/jwt | v5.4 | [Migration guide](https://github.com/golang-jwt/jwt/blob/main/MIGRATION_GUIDE.md) |
| Passwords and PINs | golang.org/x/crypto/argon2 | latest | [RFC 9106](https://www.rfc-editor.org/rfc/rfc9106) |
| IDs | google/uuid (UUIDv7) | v1.6 | [pkg.go.dev](https://pkg.go.dev/github.com/google/uuid) |
| CLI | spf13/cobra | v1.10 | [cobra.dev](https://cobra.dev/) |
| Config | caarlos0/env | v11.4 | [README](https://github.com/caarlos0/env) |
| Logs | log/slog | stdlib | |
| Metrics | prometheus/client_golang | v1.25 | |
| Webhook signatures | standard-webhooks Go library | v1.4 | [standardwebhooks.com](https://www.standardwebhooks.com/) |
| Traces | opentelemetry-go, otelgin, otelgrpc, otelhttp (bank client), otelpgx, otelriver (rivercontrib) | v1.48, v0.73, v0.14, v0.12 | [opentelemetry.io](https://opentelemetry.io/docs/languages/go/) |
| Tests | testify, testcontainers-go (postgres), rapid, goleak | v1.12, v0.45, v1.3, v1.3 | [golang.testcontainers.org](https://golang.testcontainers.org/modules/postgres/) |
| Network faults | Shopify/toxiproxy, run by the testcontainers toxiproxy module | v2.13, v0.45 | [README](https://github.com/Shopify/toxiproxy) |
| Coverage | Codecov, uploaded with GitHub OIDC (no token secret) | | [docs.codecov.com](https://docs.codecov.com/docs) |
| Load tests | k6 | v2.4 | [grafana.com/docs/k6](https://grafana.com/docs/k6/latest/) |
| API collection | Bruno, OpenCollection YAML, `bru` CLI | v4.4 | [docs.usebruno.com](https://docs.usebruno.com/) |

## Quality tools

| Checks | Tool | Version |
|---|---|---|
| Go | golangci-lint (gofumpt, gci and about 35 linters) | v2.16 |
| Go vulnerabilities | govulncheck | v1.11 |
| SQL migrations | squawk | v2.75 |
| Queries | `sqlc diff`; every query runs against Postgres in the tests | v1.31 |
| OpenAPI | Spectral, `spectral:oas` and OWASP rules | v6.17 |
| OpenAPI changes | `oasdiff breaking` | v1.46 |
| Protobuf | `buf lint`, `buf breaking` | v1.76 |
| Alert rules | `promtool check config`, `promtool test rules` | v3.17 |
| Dockerfile | hadolint | v2.16 |
| Workflows | actionlint, zizmor | v1.7, v1.33 |
| Shell | shellcheck | v0.12 |
| Secrets | gitleaks | v8.30 |
| Spelling | typos | v1.53 |
| Commits | commitlint with `@commitlint/config-conventional` | v21.3 |
| Git hooks | lefthook | v2.3 |
| Image | trivy, cosign | v0.77, v3.1 |
| Releases | release-please-action | v5.0 |

Each tool is pinned to an exact version. No `latest`.
- Go tools are `tool` lines in `tools/go.mod`, a module of their own so their dependencies never change the service's, run with `go tool -modfile=tools/go.mod <name>`. Dependabot updates them.
- golangci-lint is the exception: its docs support only the release binary. `make setup` installs it into `bin/`; CI uses `golangci-lint-action`. The version is pinned in both `Makefile` and the workflow and changes in the same commit.
- Node.js tools (Spectral and its OWASP ruleset, squawk, Bruno CLI, commitlint) are exact versions in `package.json` with `package-lock.json`, installed by `npm ci` and run with `npx --no`; Dependabot updates them. The Node.js version is in `.nvmrc`.
- Bruno CLI 4.4 pins dependencies with published advisories (axios, ws, domutils, faker, csv-parse, uuid, Google auth). `overrides` in `package.json` lift each to its patched release; the whole Bruno collection, with the JUnit reporter, passes on them. Drop an override once Bruno's own range includes the fix, and run the collection after changing any of them.
- `tools/go.mod` raises `mholt/archives` above what gitleaks asks for, to v0.1.5, which reads rar and xz through the patched `rardecode` and `xz`. Raising `rardecode` alone breaks the gitleaks build.
- gitleaks is a Go tool like the others, so the hook, CI and the nightly full-history scan use the same version. It runs its default rules; a finding checked and known safe goes in `.gitleaksignore` by fingerprint, never as an allowlist pattern.
- `test/upgrade/run.sh` reads Bruno's JSON report with `jq`, which GitHub's runners carry; locally it is a prerequisite in CONTRIBUTING.
- Docker images (oasdiff) are pinned in `Makefile`, other images in the workflow. Every action is pinned by its full commit SHA with the release in a comment (`actions/checkout@<sha> # v7.0.1`), as GitHub advises: a tag can be moved, as `trivy-action`'s were in March 2026. zizmor fails CI on an action pinned by tag; Dependabot updates the SHA and the comment together.

## Usage rules taken from the docs

### Gin and the HTTP contract
- `openapi.yaml` is the source of truth. Handlers implement the generated `StrictServerInterface`; they never read `gin.Context` bodies themselves.
- Validate requests with `gin-middleware` v1.2.1 or later. It keeps the value it validated, so the handler does not decode the body a second time. A second decode with `encoding/json` matches keys without case and lets `{"role":"user","ROLE":"admin"}` bypass the schema.
- Build the router with `gin.New()`, never `gin.Default()`: our own recovery, logging and tracing middleware replace Gin's.
- `gin.SetMode(gin.ReleaseMode)` outside development. Call `SetTrustedProxies` with the real proxy list, or `nil`; otherwise `ClientIP()` trusts a forged `X-Forwarded-For` and rate limits can be bypassed.
- Serve through `http.Server` with `ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`, `IdleTimeout` and `MaxHeaderBytes`, and stop it with `Shutdown`.

### pgx, transactions and sqlc
- Build the pool with `pgxpool.ParseConfig` then `NewWithConfig`. `NewWithConfig` does not connect, so start-up pings the database before reporting ready.
- A transaction goes through `postgres.InTx`, or `InTxValue` when it returns a value: `pgx.BeginFunc` commits when the function returns nil and rolls back otherwise, and the helper retries the whole function on `40001` (serialization failure) and `40P01` (deadlock). Repositories join it with `WithTx(tx)`. Never retry part of a transaction.
- sqlc: `sql_package: pgx/v5`, `emit_pointers_for_null_types: true`, `emit_empty_slices: true`, `query_parameter_limit: 2`, `uuid` mapped to `github.com/google/uuid`. Each domain owns its queries and its generated package. CI runs `sqlc diff`, and every query runs against Postgres in the tests.
- Money columns are `bigint` minor units. Never `float`, never `numeric` in Go code paths.

### goose and squawk
- Migrations are embedded with `//go:embed` and run through `goose.NewProvider` with the Postgres session locker, so two instances starting together cannot both migrate.
- `-- +goose NO TRANSACTION` only for `CREATE INDEX CONCURRENTLY` and similar.
- squawk runs with `assume_in_transaction = true` and `pg_version = "18"`.

### River
- A job that must happen because of a money change is inserted with `InsertTx` in the same transaction. It becomes visible only after commit, and disappears on rollback.
- `Kind()` strings never change once released. Retry limits are set per job with `InsertOpts`; uniqueness with `UniqueOpts`.
- River's schema is added as goose migrations, so there is one migration history.

### Auth
- JWT v5: parse with `WithValidMethods`, `WithIssuer`, `WithAudience`, `WithExpirationRequired` and a small `WithLeeway`. Claims embed `RegisteredClaims`. Signing uses EdDSA keys from config, with a key ID for rotation.
- Compare errors with `errors.Is(err, jwt.ErrTokenExpired)`, not by message.

### gRPC
- `buf.yaml` v2 with `lint: STANDARD` and `breaking: FILE`. `make lint-contracts` runs `buf breaking` against `BASE_REF`: the base branch of a pull request, or the previous commit on a push.
- Remote plugins in `buf.gen.yaml` are pinned. Generated code is committed and checked for drift.
- Trace with `otelgrpc.NewServerHandler` through `grpc.StatsHandler`; the interceptor API was removed.
- `otelriver` with `EnableTracePropagation` stores the inserting span's context in the job's metadata; the work span links to it rather than joining its trace, as OpenTelemetry's messaging conventions advise for work done later.

### Tests
- Postgres tests use `testcontainers-go/modules/postgres`: one container per test binary, migrated once into a template database. Each test gets its own database with `CREATE DATABASE ... TEMPLATE`, dropped when it ends, so tests can run in parallel. No test database is named `postgres`.

### Bruno
- The collection is stored as OpenCollection YAML (the Bruno default) under `bruno/`. Every request has tests.
- CI runs `bru run --env local --reporter-junit`, the environment developers use, against the stack started by Docker Compose. Secrets go through `--env-var`, never into the collection.

### Releases
- release-please with `include-component-in-tag: false`, so tags are `v1.2.3`.

## Observability stack

Started by `make up-observability` only; pinned in `deploy/compose.yaml`.

| Part | Image | Version |
|---|---|---|
| Collector (traces in, container logs read) | otel/opentelemetry-collector-contrib | 0.167 |
| Metrics and alert rules | prom/prometheus | v3.17 |
| Traces | grafana/tempo, monolithic on local disk | 3.1 |
| Logs | grafana/loki, OTLP ingestion | 3.7 |
| Dashboards | grafana/grafana | 13.4 |
