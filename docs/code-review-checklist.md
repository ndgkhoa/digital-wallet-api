# Code review checklist

Use this for every change before calling it done, and for every review. Read the whole function around a change, not only the diff. Go from top to bottom: a design problem makes later points irrelevant.

A finding needs a concrete failure: this input or state gives this wrong result. Where a test can show it, write the failing test first, then fix. Anything without a failure is a `nit`; nits never block.

## 1. Design
- [ ] The change is needed now, sits in the right domain package, and is the simplest version that works.
- [ ] Dependencies follow `docs/code-standards.md`: adapters → domain → platform. A domain package imports no Gin, gRPC or other domain's tables.
- [ ] A new dependency or tool is maintained, pinned, worth more than a small amount of own code, and the one most projects use for the job; anything less common needs a reason in `docs/tech-stack.md`. Its license allows commercial use (MIT, BSD, Apache 2.0, MPL 2.0).
- [ ] A decision in `docs/` or the plan is not reversed without asking the owner.
- [ ] The domain has the standard files from `docs/architecture-and-patterns.md`, and each holds only its own kind of code.
- [ ] Aggregates keep fields unexported and change state only through methods that check the rules. Constructors reject invalid input.
- [ ] sqlc types do not leave `repository.go`. Handlers hold no business rules; services hold no SQL or HTTP.
- [ ] A pattern is used because it solves a problem named in that document, not for its own sake. No pattern from the "do not use" list.
- [ ] Names follow the conventions table in `docs/code-standards.md`.

## 2. Money
- [ ] Every new journal entry balances to zero per currency, and the test proves it.
- [ ] Amounts are `money.Amount` in minor units. No `float`, no unchecked `+` on `int64`.
- [ ] Nothing updates or deletes journal rows. Corrections are reversing entries.
- [ ] Balance checks and the postings that depend on them happen in the same transaction, after the accounts are locked.
- [ ] Accounts are locked in ascending ID order. No other lock order exists in the change.
- [ ] Fees, limits and holds are taken from the same snapshot that the posting uses.
- [ ] Business days and months, rounding and fees follow `docs/business-rules.md`; tests cover the edges around midnight business time.
- [ ] A state machine change (transfer, deposit, withdrawal, hold, settlement) lists every allowed transition, and the database rejects the others.

## 3. Retries and idempotency
- [ ] Every operation that moves money is safe to repeat: same key and same body give the first result; same key and a different body give 422.
- [ ] A timeout or lost reply from the bank leaves the operation `pending`, never `failed`. Only a definite answer moves it on.
- [ ] Incoming callbacks are deduplicated and may arrive late, twice or out of order.
- [ ] Jobs and outgoing webhooks are inserted with `InsertTx` in the transaction that caused them.
- [ ] Retries have a limit and backoff. Permanent errors are not retried.

## 4. Database
- [ ] SQL lives in `queries.sql`, and generated code is up to date (`make generate` gives no diff).
- [ ] Every query has an index that fits it. Check `EXPLAIN` for anything on a large table.
- [ ] Constraints in the database back the rule in Go: `not null`, `check`, unique, foreign keys.
- [ ] The migration works while the previous release still runs, and squawk passes. Indexes on existing tables are built `CONCURRENTLY`.
- [ ] Transactions are short: no network call, no bank call, no sleep inside one.
- [ ] The transaction helper retries the whole function on serialization failure and deadlock, and the function has no side effect outside the database.

## 5. Security
- [ ] Every endpoint checks who the caller is and that they own the resource. A wallet ID from another user returns 404, not 403.
- [ ] Input is validated by the OpenAPI or protovalidate rules, and the domain checks its own invariants again.
- [ ] Passwords use argon2id; PINs use an HMAC pepper and then argon2id; wrong PIN attempts are limited and locked.
- [ ] Tokens are checked for algorithm, issuer, audience and expiry.
- [ ] Secrets, tokens, PINs and account numbers never reach logs, errors, metrics, traces or the repository.
- [ ] Admin actions write an audit record in the same transaction.
- [ ] Rate limits key on the user, and on the trusted client IP for anonymous routes.
- [ ] New personal data has a row in `docs/security-and-data-protection.md` with purpose, storage and retention.
- [ ] The app's database role still cannot run DDL or change journal and audit rows.

## 6. API contract
- [ ] `openapi.yaml` or the proto changed first; Spectral and `buf lint` pass; `oasdiff breaking` and `buf breaking` pass, or the change is a new version.
- [ ] Errors are RFC 9457 problems with a documented `code`. Status codes match the table in the spec.
- [ ] Lists are paginated with a cursor and have a maximum page size.
- [ ] Every error code returned is in `docs/error-codes.md` and `openapi.yaml`.
- [ ] Breaking changes and deprecations follow `docs/versioning-and-compatibility.md`.
- [ ] The Bruno collection has a request with tests for the new or changed endpoint.

## 7. Concurrency
- [ ] Every goroutine has an owner, a way to stop, and something that waits for it.
- [ ] Blocking calls take a context with a deadline.
- [ ] Shared state is guarded on reads too. `go test -race` covers the new path.

## 8. Performance
- [ ] A change on a hot path (moving money, login, a query on a large table) has a number: a benchmark, or `make load` compared with `docs/benchmarks.md`.
- [ ] No query runs once per item in a loop; lists are fetched in one query with a limit.
- [ ] A row every request touches (a system account, a counter) is not locked on the hot path, or is split.
- [ ] Expensive work (hashing, network calls) stays outside transactions and locks unless the lock is the point.

## 9. Errors
- [ ] No error is dropped. `_ =` only where failure changes nothing, such as a deferred Close after the result is known.
- [ ] Errors are wrapped with the action and compared with `errors.Is` or `errors.As`.
- [ ] Errors are returned or logged, never both.
- [ ] Clients never see internal details. A 500 has only the request ID.

## 10. Tests
- [ ] The test fails without the change. Run it that way once.
- [ ] Behaviour is tested against real Postgres, not mocks of our own code.
- [ ] Money rules have a property test; concurrent paths have a test with many goroutines on the same account.
- [ ] Tests check exact errors (`require.ErrorIs`), have no fixed sleeps, and were not weakened to pass.
- [ ] Test files, names, shape, assertions and doubles follow `docs/testing-conventions.md`.

## 11. Clean code
- [ ] Names say what a thing is or does, with one word per concept across the code base.
- [ ] A function does one thing at one level of detail; errors return early; cognitive complexity is 15 or below.
- [ ] No boolean parameter switches behaviour. Two results of the same type are named.
- [ ] No logic is repeated a third time, and no abstraction exists for a future need.
- [ ] Numbers with a meaning have a name. No unused or commented-out code.
- [ ] Comments follow `docs/comment-conventions.md`: only where needed, they say why, and they are true for the current code.
- [ ] Refactoring and behaviour changes are separate commits.

## 12. Operations
- [ ] A new failure shows up in a metric, a readiness check or the canonical log line with enough context to act.
- [ ] Logging follows `docs/logging-conventions.md`: no new log lines in domain code, the right level, keys from `logkey`, no sensitive data.
- [ ] Metric labels have few values. No user or account IDs.
- [ ] Every new outbound call has the timeout, retry rule and failure behaviour from `docs/timeouts-and-failure-modes.md`.
- [ ] New configuration has a safe default, is validated at start-up, and is listed in `docs/configuration.md`; `.env.example` changes only if a local run needs it.
- [ ] A rolling restart from the previous version works: old and new code run together for a while.
- [ ] README, `docs/` and the runbook still match the code.

## Before finishing
- [ ] `make check` passes on the final code.
- [ ] Commits and the PR title follow `docs/code-standards.md`, with no plan phase numbers or AI references.
- [ ] The PR template is filled in, including how it was tested.

## Sources
- [Google: what to look for in a code review](https://google.github.io/eng-practices/review/reviewer/looking-for.html)
- [Go Code Review Comments](https://go.dev/wiki/CodeReviewComments), [Google Go style guide](https://google.github.io/styleguide/go/guide), [Uber Go style guide](https://github.com/uber-go/guide/blob/master/style.md)
- [OWASP API Security Top 10](https://owasp.org/API-Security/)
- [Modern Treasury: designing ledgers](https://moderntreasury.com/journal/designing-ledgers-with-optimistic-locking), [Stripe Ledger](https://stripe.dev/blog/ledger-stripe-system-for-tracking-and-validating-money-movement)
- [Idempotency-Key HTTP header draft](https://datatracker.ietf.org/doc/draft-ietf-httpapi-idempotency-key-header/)
