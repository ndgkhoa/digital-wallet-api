# Code standards

Every change follows this file from the first commit, together with:
- [Architecture and patterns](architecture-and-patterns.md): where code goes and which pattern it uses.
- [Comment](comment-conventions.md), [testing](testing-conventions.md) and [logging](logging-conventions.md) conventions.
- [Business rules](business-rules.md): business time, rounding, fees, limits.
- [Error codes](error-codes.md): every code the API returns.
- [Timeouts and failure modes](timeouts-and-failure-modes.md): deadlines, retries, behaviour when a dependency is down.
- [Security and data protection](security-and-data-protection.md): threats, database roles, personal data.
- [Service level objectives](service-level-objectives.md) and [versioning and compatibility](versioning-and-compatibility.md).

Reviews use [the checklist](code-review-checklist.md); releases use [quality assurance](quality-assurance.md). Library rules are in [tech stack](tech-stack.md). Decisions are recorded as ADRs in `docs/adr/` from [the template](templates/adr.md).

## Project layout

```
cmd/wallet/            one binary: serve, worker, migrate, reconcile, verify, seed, keygen, certs, healthcheck
cmd/banksim/           simulated bank, only for development and tests
api/openapi.yaml       public HTTP contract, the source of truth
api/proto/             internal gRPC contract
internal/
  app/                 builds and starts everything; the only place that wires packages together
  platform/            certs, clock, httpserver, ids, postgres, ratelimit, redis, sealing, telemetry
  idempotency/         claim, finish and replay idempotency keys for every money-moving use case
  sample/              sample users from data.json, shared by seed, tests, Bruno and k6
  money/               Amount value object and its arithmetic
  testkit/             test data builders and the shared Postgres container; tests only
  ledger/              accounts, journal entries, balances
  identity/            users, sessions, PIN, roles
  transfer/            wallet to wallet, fees
  limits/              per transaction, daily and monthly limits shared by everything that sends money
  funding/             deposits and withdrawals through the bank
  bank/                HTTP client of the bank: timeouts, retries, circuit breaker, callback signatures
  banksim/             the simulated bank that cmd/banksim serves
  jobs/                River client and workers, the adapter for background work
  hold/                authorise, capture, release, refund
  reconcile/           settlement files, matching, breaks
  audit/               who did what
  webhook/             outgoing events
  httpapi/, grpcapi/   thin adapters: decode, call a domain service, encode
migrations/            goose SQL files, embedded
bruno/                 API collection with tests
test/load, test/chaos     k6 scenarios and the chaos run
test/upgrade             upgrade test from the last release
test/lint                comment and declaration checks
deploy/                Dockerfile, compose.yaml, Grafana and alert rules
```

- Packages are named after the business area, not the layer. There is no `models`, `utils`, `common`, `helpers`, `services` or `repository` package.
- A domain package holds its types, its service, its SQL (`queries.sql`) and its generated store (`<domain>/store`). It never imports `httpapi`, `grpcapi`, Gin or gRPC.
- Domains talk to each other through exported functions that take a `pgx.Tx` when they must share a transaction. `transfer` calls `ledger.Post(ctx, tx, entry)`; it never writes ledger tables itself.
- Dependency direction: `httpapi`, `grpcapi` → domain → `platform`. `app` imports everything. The linter enforces it with `depguard`.
- Interfaces are declared by the package that uses them, and only when there are two implementations or a test needs a fake of something outside the process (the bank, the clock). Never for our own Postgres code: tests use a real database.
- Every domain has the same set of files and uses the patterns in [architecture and patterns](architecture-and-patterns.md).

## Naming and shape conventions

| Thing | Convention | Example |
|---|---|---|
| Go files | lowercase `snake_case`, named after the main type or topic | `transfer.go`, `fee_policy.go`, `bank_client.go` |
| Order inside a file | declarations first (constants, errors, types; a type's constants right after it), then the constructor, exported methods, unexported helpers; nothing is declared below a function | `type Status string` then its `const` block |
| Receivers | one or two letters of the type, the same in every method; pointer receivers for types with state | `func (s *Service)`, `func (t *Transfer)` |
| Constructors | `New` or `NewX`; required dependencies in a `Deps` struct; return an error if one is missing | `transfer.NewService(transfer.Deps{...})` |
| Use case input | `<Verb>Command` struct; the service checks it with an unexported `validate` | `SendCommand`, `WithdrawCommand` |
| Domain errors | `Err<Reason>` for sentinels, `<Reason>Error` for types; API code is `snake_case` of the reason | `ErrInsufficientFunds` → `insufficient_funds` |
| Events and job kinds | `<domain>.<past_tense_verb>`; never renamed once released | `transfer.completed`, `withdrawal.settle` |
| Environment variables | `WALLET_<AREA>_<NAME>` | `WALLET_DB_URL`, `WALLET_HTTP_ADDR` |
| Migrations | goose sequence, `NNNNN_<verb>_<object>.sql` | `00004_create_transfers.sql` |
| Indexes and constraints | `<table>_<columns>_<idx\|key\|check\|fkey>` | `transfers_sender_id_created_at_idx` |
| Proto | package `wallet.v1`, services `<Noun>Service`, RPCs `VerbNoun` | `PaymentService.CapturePayment` |
| OpenAPI | `operationId` in `camelCase` matching the Go method; tags per domain | `createTransfer` |
| Bruno | one folder per domain, requests named `<verb> <noun>` | `transfers/create transfer.yml` |
| Make targets | verb or verb-noun, documented by `make help` | `make generate`, `make test-e2e` |

The linters enforce what they can: `make lint-declarations` fails on a type, constant or variable below a function; `depguard` keeps `store` packages out of every file but `repository.go` and keeps Gin and gRPC out of domain packages; `forbidigo` bans `time.Now` outside `platform/clock` (and `platform/httpserver` and `jobs`, which only measure durations) and `fmt.Print*` outside `cmd`; `revive` checks receiver names and package comments.

## Go

- Formatting: gofumpt, and gci ordering imports as standard library, outside modules, this module, then blank imports. Never hand-format.
- Names follow [Effective Go](https://go.dev/doc/effective_go#names): `MixedCaps`, initialisms upper case (`ID`, `URL`, `HTTP`), no `Get` prefix, no stutter (`ledger.Entry`, not `ledger.LedgerEntry`).
- One concept, one word, everywhere: `account`, `entry`, `posting`, `hold`, `transfer`, `deposit`, `withdrawal`, `settlement`, `break`. Not `txn`, `trx` or `payment` for the same thing.
- `context.Context` is the first parameter of anything that does I/O. It is never stored in a struct.
- Services take their collaborators in a `Deps` struct and their settings in a `Config` struct, and fail if a required one is missing. Small helpers take plain parameters. No functional options unless there are many optional settings.
- Enumerations are a named string type with constants and a validity check; `exhaustive` makes every `switch` on them complete.
- Every goroutine has an owner that waits for it, usually an `errgroup`, and stops with its context. No fire-and-forget goroutines.
- No package-level mutable state. No `init()` except generated code.
- Time comes from `platform/clock`, so tests control it. Randomness and IDs come from `platform/ids`.
- Functions stay at cognitive complexity 15 or below. Files are split by topic, not by size: 150 to 500 lines is normal, as in the Go standard library; split a file when it holds two different jobs, and merge files that are slices of one.
- Comments follow [comment conventions](comment-conventions.md): only where the code cannot say it, one line, in English.

## Money

- An amount is a `money.Amount`: an immutable value of minor units and a currency, built with `money.New` or `money.Parse`. VND has no minor unit, so `Minor()` is dong. Never `float64`.
- Arithmetic goes through `money` functions that fail on overflow and on mixed currencies.
- The ledger is append-only. A mistake is corrected with a reversing entry, never `UPDATE` or `DELETE`. The database role used by the app has no such grant on journal tables.
- Every journal entry balances to zero per currency. This is checked in Go and again by a deferred constraint trigger.
- Accounts are locked in ascending ID order inside a transaction, so two transfers cannot deadlock each other.
- Business time, rounding, fees and limits follow [business rules](business-rules.md).

## Errors

- Domain errors are typed values in the domain package: `ErrInsufficientFunds`, `ErrLimitExceeded`, `*ConflictError`. Callers compare with `errors.Is` and `errors.As`.
- Wrap with the action, not the function name: `fmt.Errorf("post transfer %s: %w", id, err)`.
- Return or log, never both. Only the edge (HTTP, gRPC, worker) logs.
- HTTP errors are [RFC 9457](https://www.rfc-editor.org/rfc/rfc9457) `application/problem+json` with a stable `type` URI and our `code`, listed in [error codes](error-codes.md). gRPC uses status codes with `errdetails`. One table in each adapter maps domain errors; no adapter invents its own.
- Internal details never reach the client. A 500 response carries only the request ID.

## HTTP API

- Paths are plural nouns under `/v1`: `/v1/transfers`, `/v1/wallets/{id}/balance`. Actions that are not CRUD are sub-resources: `POST /v1/holds/{id}/capture`.
- JSON fields are `snake_case`. Amounts are strings of minor units (`"150000"`) with a separate `currency`, so JavaScript clients cannot lose precision.
- Every `POST` that moves money requires `Idempotency-Key`. Same key and same body returns the first result; same key and different body returns 422.
- Lists use cursor pagination: `?limit=` and `?cursor=`, response `next_cursor`. Never offset. The cursor is opaque to clients: base64url of the last row's UUIDv7, with rows ordered by `id`. A cursor that does not decode to a UUIDv7 is `validation_failed`; the last page has no `next_cursor`.
- An optional field without a value is left out of the response, never sent as `null`. It follows `required` in `openapi.yaml`; the generated types already omit unset optional fields.
- Times are RFC 3339 UTC. IDs are UUIDv7 strings.
- `X-Request-ID` is accepted when it is at most 64 characters of `[A-Za-z0-9-]`, otherwise replaced by a new UUIDv7; it is returned in the response header and in every problem body. `traceparent` is propagated.
- Bodies are at most 64 KiB, headers 8 KiB. Pages default to 20 items and allow at most 100.
- Deadlines and retries follow [timeouts and failure modes](timeouts-and-failure-modes.md).
- A breaking change to `openapi.yaml` or the protos needs a new version path or package; see [versioning and compatibility](versioning-and-compatibility.md).

## SQL

- Tables plural `snake_case`, primary key `id uuid default uuidv7()`, `created_at timestamptz not null default now()`.
- Constraints in the database for every rule it can hold: `not null`, `check`, foreign keys, unique indexes. Name them as Postgres would: `<table>_<column>_check`, `_key` for unique, `_fkey` for foreign keys, `_idx` for indexes (`transfers_amount_check`).
- Queries live in `queries.sql` next to the domain and are named `-- name: GetAccountForUpdate :one`. No SQL strings in domain code; `platform/postgres` holds the few infrastructure queries, such as the schema version.
- States are `text` with a named `CHECK (status IN (...))`, never `CREATE TYPE ... AS ENUM`: an enum value cannot be removed and changing the set needs more than one migration.
- No soft delete. Rows move between states; journal, posting and audit rows never change at all.
- The app connects as `wallet_app`, which cannot run DDL or change journal and audit rows; migrations run as `wallet_owner`. See [database roles](security-and-data-protection.md#database-roles).
- `SELECT ... FOR UPDATE` only inside the transaction helper. Batch work that needs longer than the app's 5 s (`wallet verify`, reconciliation) raises `statement_timeout` for its own transaction only.
- Migrations are forward-only in production. Each one is safe while the previous release still runs: add, backfill, switch, then drop in a later release. squawk must pass. A file with `-- +goose NO TRANSACTION` (for `CREATE INDEX CONCURRENTLY`) also starts with `-- squawk-disable-assume-in-transaction`, so squawk reads it as goose runs it, instead of ignoring rules one statement at a time.
- A migration changes only until a release tag contains it. Before that it may be edited in place, and local databases are rebuilt with `make down up`; after it, a change is a new migration.

## Generated code
- Output of sqlc, oapi-codegen and buf is committed, so `go build` needs no generators. `make generate` recreates it; CI fails on any diff.
- It lives in its own packages (`<domain>/store`, `httpapi/gen`, `grpcapi/gen`), is never edited by hand, and is excluded from linters and coverage.
- `.gitattributes` marks it `linguist-generated=true`, so GitHub folds it in pull requests.

## Local data
- `wallet seed` (`make seed`) fills a local database with the users in `internal/sample/data.json`: customers with and without balance, a merchant, and one user per staff role. It refuses to run unless `WALLET_ENV` is `local` or `test`.
- IDs are fixed, so Bruno's `local` environment can use them. Running it twice changes nothing.
- Balances are created through deposits posted by `ledger.Post`, never by inserting rows, so the invariants hold from the start.

## Logs, metrics, traces

- Logs follow [logging conventions](logging-conventions.md): one canonical line per request, job or bank call, written at the edge; domain code does not log; secrets never appear.
- Metric names `wallet_<area>_<thing>_<unit>`; labels have a small fixed set of values. No user or account ID labels; a label fed by the client, such as the HTTP method, maps unknown values to `_OTHER`.
- Spans are named `<domain>.<Operation>` (`ledger.Post`, `funding.Withdraw`); attributes use OpenTelemetry semantic conventions through `semconv`, and our own names from `logkey`.

## Tests

Tests follow [testing conventions](testing-conventions.md). In short: real Postgres instead of mocks, a property test for every money rule, exact error checks, no sleeps.

## Commits and branches

- [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/) with a scope from `.commitlintrc.yaml` when the change belongs to one area: `money`, `ledger`, `identity`, `idempotency`, `transfer`, `jobs`, `funding`, `bank`, `hold`, `reconcile`, `audit`, `webhook`, `api`, `grpc`, `platform`, `app`, `cli`, `banksim`, `db`, `test`, `bruno`, `docker`, `release`, `deps`. Types: `feat`, `fix`, `perf`, `refactor`, `test`, `docs`, `build`, `ci`, `chore`, `revert`. Changes to the whole repository have no scope: `docs: add the contribution guide`, `ci: add the CI gates`.
- Subject imperative, no full stop, header at most 72 characters, body lines at most 100. It describes the change, never a plan phase.
- One change per commit. Refactoring is its own commit. Breaking changes use `!` and a `BREAKING CHANGE:` footer.
- Branches: `type/short-description` from `develop`, merged into `develop` by a pull request with a rebase, so `develop` stays linear. `develop` merges to `main` for a release with a merge commit, as git-flow does, so `main` shows each release's merge; the release commit comes back to `develop` by a rebased pull request. Both branches are protected: green CI, no force pushes, no deletion; `main` also needs the `upgrade` check. A merged branch is deleted.
