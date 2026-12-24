# Agent instructions

A double-entry digital wallet API in Go. Money correctness comes before everything else.

## Before writing code
Read the docs that cover the change. They are the rules; code that disagrees with them is a bug in one of the two, and both change in the same pull request.

| Change | Read |
|---|---|
| Any Go code | [code standards](docs/code-standards.md), [architecture and patterns](docs/architecture-and-patterns.md) |
| Comments | [comment conventions](docs/comment-conventions.md) |
| Tests, CI gates, releases | [testing conventions](docs/testing-conventions.md) for how a test is written; [quality assurance](docs/quality-assurance.md) for test levels, gates and releases |
| Logs, metrics, traces, alerts | [logging conventions](docs/logging-conventions.md), [service level objectives](docs/service-level-objectives.md), [runbook](docs/runbook.md) |
| Money flows, balances, limits | [business rules](docs/business-rules.md), [ledger design](docs/ledger-design.md) |
| Errors returned to clients | [error codes](docs/error-codes.md) |
| Timeouts, retries, dependencies | [timeouts and failure modes](docs/timeouts-and-failure-modes.md) |
| Personal data, secrets, roles | [security and data protection](docs/security-and-data-protection.md) |
| API or schema changes | [versioning and compatibility](docs/versioning-and-compatibility.md), [API guide](docs/api-guide.md) |
| Configuration | [configuration](docs/configuration.md); `.env.example` only if a local run needs it |
| Libraries and tools | [tech stack](docs/tech-stack.md); check the library's current docs before using an API |

Follow the patterns already in the closest package before inventing a new one.

## Commands
- `make setup` once: the golangci-lint binary and Git hooks.
- One test: `go test -race -run 'TestSend_SameKeyReplaysTheFirstResult' ./internal/transfer/`. Tests that start containers need Docker; `make test-short` skips them.
- End to end: `make up`, then `make test-e2e` (it seeds and runs Bruno); `make down` to stop. `make help` lists the rest.
- `make generate` after editing `api/openapi.yaml`, `api/proto/` or any `queries.sql`.

## Before saying a change is done
The [definition of done](docs/quality-assurance.md#definition-of-done) applies to every change. In practice:
- `make check` passes before every push: tidy, generated code, Go, test-convention, comment and declaration linters, SQL lint, all tests with `-race`, govulncheck, gitleaks. Never commit with a failing linter; fix first.
- `make lint-sql` after a migration or query change; `make lint-contracts` after an API change; Bruno on a fresh stack after a change a client can see.
- New lines are at least 90% covered (Codecov checks the pull request).
- Go through [the review checklist](docs/code-review-checklist.md).

## Traps
- `time.Now` is banned outside `platform/clock`: take the clock from the service.
- A test that calls `t.Setenv` cannot call `t.Parallel`.
- gitleaks scans test files: build test keys and secrets at run time, never as literals.
- Markdown goes in `docs/` or `plans/` only; `plans/reports/` stays local and is never committed.

## Never
- Edit generated code (`*/gen/`, `*/store/`).
- Add `//nolint` without the linter name and a reason.
- Change a migration that a release tag contains.
- Commit secrets or `.env` files.
- Put plan, phase or review-finding references in code, file names or commit messages.
- Pin a GitHub Action by tag: use its full commit SHA with the release in a comment.

## Commits and pull requests
- Conventional Commits, checked by commitlint; scopes are in `.commitlintrc.yaml`. See [commits and branches](docs/code-standards.md#commits-and-branches).
- A bug fix starts with a test that fails without it. A refactor is its own commit, apart from behaviour changes.
- A change to a plan in `plans/` rides with the commit it describes, never alone.
- Branch from `develop` and open the pull request into `develop`; it merges by rebase. Fill in `.github/pull_request_template.md`.
