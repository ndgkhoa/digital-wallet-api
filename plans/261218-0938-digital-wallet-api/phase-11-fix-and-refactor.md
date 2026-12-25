---
phase: 11
title: "Fix and refactor"
status: completed
priority: P1
dependencies: [10]
---

# Phase 11: Fix and refactor

## Overview
After v1.0.0 the owner decided (2026-12-24) to bring the repository to standard before adding anything: this phase fixes what is wrong and refactors what is hard to read or change, with the money invariants and every test kept green. It is a phase, not a freeze: new features follow it, released as new versions.

## Rules
- No new endpoint, flow or product capability during this phase. A change that a fix needs (a column, a trigger, an error) is allowed and says why.
- Every bug gets a failing test first. Refactoring and behaviour changes go in separate commits.
- Docs and code change together; a doc that promises what the code lacks is fixed in the doc.
- Regulatory features for a real launch stay out of scope (see `plan.md`).

## Done
- Business logic review against docs and regulation: `plans/reports/business-logic-review-261224-0826-code-vs-docs-vs-regulation-report.md` (not committed).
- PR #24: closing a wallet with money on its way refused; refund to a closed payer refused; deposit reference found in the bank's text; capture after expiry refused; transfer quote and wallet freeze, which the docs already promised; docs corrected to the code.
- PIN cap: three lockouts in a row (15 wrong PINs) block the PIN until it is set again with the password (NIST SP 800-63B).
- Docker and seed review (`plans/reports/docker-seed-review-261224-0930-against-common-practice-report.md`): build context allowlisted; gRPC port exposed; wallet and worker share one `x-wallet-env`; Tempo runs as its own user; `.env` loading documented.
- Images follow major tags where the image publishes them (Postgres 18, Redis 8, Loki 3, Prometheus 3, Go 1.27), by the owner's choice on 2026-12-24 over pinning digests; images without a major tag keep their exact version.
- Shared sample data: `internal/sample/data.json` feeds the seed, every test fixture, the Bruno environments (kept equal by a test) and k6.
- Test and Bruno review (`plans/reports/test-bruno-review-261224-1017-against-official-usage-report.md`): one Bruno environment; `folder.yml` per folder with its order and token, requests inherit; gRPC requests tested and on `grpcUrl`; one key style; `needs-grpc` tag. Shared test helpers in `testkit` (customer, ledger, owner SQL, failure injection); testing docs match the code; no sleep in the shutdown test; `usetesting` lint; tests run shuffled.
- Structure and pattern review (`plans/reports/structure-patterns-review-261224-1046-against-go-practice-report.md`): funding's bank ports speak funding's types and errors, `internal/bank` maps its wire format; hold and reconcile reach users, deposits and withdrawals through identity and funding; one idempotency key rule; one amount parser in `httpapi`; sqlc only behind repositories; gci orders imports; the architecture doc matches the code. `transfer.completed` stays a no-op job, kept as the place for future subscribers (owner's choice, 2026-12-24).
- Library and tool review (`plans/reports/libs-tools-review-261224-1123-against-official-usage-report.md`): gitleaks ignores three known findings by fingerprint and scans all history nightly; bank and webhook HTTP transports keep Go's limits; backups are written whole and checked before a restore; make runs bash with pipefail; one `make bruno`; release images also get `:<major>`; `sqlc vet` (no rules) dropped; depguard covers every store; transactions use backoff and `pgx.BeginFunc`; the spec is validated on load; references use `crypto/rand.Text`.
- Security, database, API and observability review (`plans/reports/security-db-api-observability-review-261224-1327-against-standards-report.md`): passwords of 15 to 128 characters (NIST SP 800-63B-4, single factor) and common passwords and PINs refused (ASVS 6.2.4), sample PIN now 582047; OWASP API security headers; the app only reads views; `info.version` follows releases; `Location` on new transfers and withdrawals; the moving-money SLIs include merchant gRPC payments; metrics and alerts for River jobs, the Postgres pool and bypassed rate limits.
- Clean code review (`plans/reports/clean-code-review-261224-1430-naming-functions-duplication-errors-secrets-report.md`): deployed environments refuse the local bank callback secret; gRPC webhook handlers never panic on a bad ID; one process setup for serve and work; `InTxValue`; an `Environment` type; one config check per command and one CLI loader; argument structs; repositories named alike; five one-function files folded into their topic; every comment in every file type one line of at most 80 characters. Kept on purpose: hold's captured, released and refunded stay `int64` (bounded by the hold's `money.Amount`), `app.Info` keeps its name, and exported names need no doc comment (owner's rule).
- Docs review: every doc checked against code, CI and GitHub settings. Eighteen claims that disagreed with the code fixed; rules nobody ran either automated or removed (definition of ready, 429 objective, error budget policy until production); three objectives without an SLI marked as such; Bruno reaches `wallet_frozen`; `AGENTS.md` gains commands, traps and workflow; diagrams aligned and the README cut to what `docs/` does not already say. GitHub: `commits` required, Dependabot security updates on, rebase merges only, merged branches deleted.
- Development tools (PR #34): the 12 Dependabot alerts, all in tools, cleared on `develop`. gitleaks reads archives through `mholt/archives` v0.1.5 with the patched rar and xz readers (raising rardecode alone broke its build, so Dependabot's #31 and #32 were closed); npm overrides lift what Bruno CLI 4.4.0 pins. Security updates target `main`, the default branch the owner keeps, so each is redone on `develop`.
- Actions pinned by full commit SHA with the release in a comment, by the owner's choice on 2026-12-24 after the March 2026 trivy-action tag compromise (46 of 61 surveyed repositories pin this way); zizmor's `hash-pin` policy fails CI on a tag.
- SLIs for the three objectives that had none: the worker measures a reported withdrawal's wait from callback to final state and a first-try webhook's wait from queue to 2xx, and counts each business date reconciled by 06:00 (a date without a file is late, once due); 30-day ratios in `recording.yml`, tested in `recording_test.yml`. The breaker log line the docs review asked for already existed in `bank.Client.call`; that finding was wrong.

- Tests that failed only on an overloaded machine (load above 20 on 10 CPUs) are steady: test connections wait 10 s for a lock and 15 s for a statement instead of the app's 2 s and 5 s, and the shared test Redis allows 5 s instead of 500 ms. They test correctness under contention, not the machine's speed; no test relies on those timeouts, and the one that tests a Redis it cannot reach keeps the service's. `make check` passed twice at full parallelism at load 27.
- Money flows are debit and credit tables, one row per posting, as accounting guides for developers show them (Modern Treasury). Mermaid was tried for the diagrams and dropped by the owner's choice: it drew them too tall, so the hand-drawn diagrams stay.
- Comments outside Go were checked for length only, so headers of several lines stayed in scripts, configs and lists. They are one line now, and `make lint-comments` (pre-push and CI) fails on any comment longer than 80 characters or longer than one line, in Go, SQL, YAML, TOML, shell, Make and list files.
- The release checklist's manual runs are workflows: `upgrade` runs on every pull request into `main` (`make test-upgrade`): 1.0.0 with its data and its own collection, the new migrations under it, then the new image on that data, called as 1.0.0 was, and `wallet verify`. The new release refuses 1.0.0's sample PIN 147258 on purpose (common PIN), so three of 1.0.0's requests are listed in `test/upgrade/known-changes.txt`. The release workflow's `smoke` job runs the collection on the published digest.
- Rule-by-rule review of everything since v1.0.0 (`plans/reports/senior-review-261224-2244-changes-since-docs-review-report.md`, not committed). First fix: reconciliation read settled money through a second connection, outside its transaction and its 60 s statement timeout, since the structure refactor; `funding.Settled` now takes the run's transaction, proved by a run on a one-connection pool.
- Review fixes: the reconciliation collector reads breaks and timeliness apart, so a failed timeliness read no longer hides the break gauges SettlementBreakOlderThanADay watches; a blank freeze reason is `min_length`, the code the schema gives an empty one; a test guards that a retried webhook stays out of the delay objective.
- Review refactors: 26 declarations below functions in 22 files moved up (14 added since v1.0.0) and `make lint-declarations` guards the rule, which now allows a type's constants right after it; the job metrics live in one file; `wrongPIN` names its outcome and error; timeliness keys dates as strings and loses a dead branch, and its test is one case per test.
- PR #36 (recorded late): every diagram line meets its box at a junction or an arrow.
- Review docs: QA no longer claims Codecov is required, and lists the upgrade test and every lint the gate runs; layouts name `test/upgrade` and `test/lint`; the architecture doc writes down the one cross-domain read (the invariant joins of `wallet verify`) and the files each domain adds; error-codes' example is a real validation failure and the field codes are listed; `make test-upgrade` warns that it replaces the stack, fails on a stale known change, and needs `jq`, now a listed prerequisite; merging into `main` is a merge commit with `upgrade` required, as git-flow does.
- The `commits` gate skips Dependabot's commits inside a range too, as it skips its pull requests: the v1.1.0 release pull request failed on d092c84, a Dependabot header of 76 characters.
- Released v1.1.0 on 2026-12-25: four `feat` commits since v1.0.0 (wallet freeze, transfer quote) made it a minor release.
- Whole-repo clean-code review after v1.1.0 (`plans/reports/final-review-261225-0916-code-standards-and-clean-code-whole-repo-report.md`, not committed), fixed as refactors:
  - The contract error type is `contractViolationError`; domain errors reuse the schema's field codes through constants.
  - gRPC status reasons used more than once are constants.
  - Every command is checked by an unexported `validate` (the code standards said `Validate()`); registration keeps the phone number it parsed instead of dropping the error; the PIN rules are tested through `SetPIN`.
  - Five more transactions return their result with `InTxValue`; registration splits the merchant check from the error check.
  - Audit detail keys and the masked phone lengths are named.
  - The bank keep-alive (30 s, as `http.DefaultTransport`; `net.Dialer` alone would use 15 s) and the log-level body limit are named.
  - The bank simulator stops late callbacks with a channel, not a stored context, and takes faults instead of a flag.
  - The gRPC server waits for its graceful-stop goroutine after a forced stop.
  - Upward arrows in the README and architecture diagrams end below the box, as downward ones end above it, instead of on its border.

## Next
- Postgres 19 (Dependabot #50) waits for the owner's decision.

## Success criteria
- [x] `make check`, CI and the nightly chaos and fuzz runs stay green after every change.
- [x] No open finding from the review report that is in scope.
