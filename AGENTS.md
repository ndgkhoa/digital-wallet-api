# Agent instructions

A double-entry digital wallet API in Go. Money correctness comes before everything else.

## Before writing code
Read the docs that cover the change. They are the rules; code that disagrees with them is a bug in one of the two, and both change in the same pull request.

| Change | Read |
|---|---|
| Any Go code | [code standards](docs/code-standards.md), [architecture and patterns](docs/architecture-and-patterns.md) |
| Comments | [comment conventions](docs/comment-conventions.md) |
| Tests | [testing conventions](docs/testing-conventions.md) |
| Logs, metrics, traces | [logging conventions](docs/logging-conventions.md) |
| Money flows, balances, limits | [business rules](docs/business-rules.md) |
| Errors returned to clients | [error codes](docs/error-codes.md) |
| Timeouts, retries, dependencies | [timeouts and failure modes](docs/timeouts-and-failure-modes.md) |
| Personal data, secrets, roles | [security and data protection](docs/security-and-data-protection.md) |
| API or schema changes | [versioning and compatibility](docs/versioning-and-compatibility.md) |
| Libraries | [tech stack](docs/tech-stack.md); check the library's current docs before using an API |

Follow the patterns already in the closest package before inventing a new one.

## Before saying a change is done
- `make generate` after editing `api/openapi.yaml` or any `queries.sql`.
- `make check` passes before every push: tidy, generated code, Go and test-convention linters, SQL lint, all tests with `-race`, govulncheck, gitleaks. Never commit with a failing linter; fix first.
- `make lint-sql` after a migration or query change; `make lint-contracts` after an API change.
- Go through [the review checklist](docs/code-review-checklist.md).

## Never
- Edit generated code (`*/gen/`, `*/store/`).
- Add `//nolint` without the linter name and a reason.
- Change a migration that a release tag contains.
- Commit secrets or `.env` files.
- Put plan, phase or review-finding references in code, file names or commit messages.

## Commits
Conventional Commits, checked by commitlint; scopes are in `.commitlintrc.yaml`. See [commits and branches](docs/code-standards.md#commits-and-branches).
