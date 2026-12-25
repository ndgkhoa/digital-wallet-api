# Comment conventions

Names and types carry the meaning. A comment is added only when the reader needs something the code cannot say. Reasons longer than a line go in `docs/`, an ADR or the commit body.

Based on [Go Doc Comments](https://go.dev/doc/comment), [Go Code Review Comments](https://go.dev/wiki/CodeReviewComments#comment-sentences) and the [Google Go style guide](https://google.github.io/styleguide/go/decisions#commentary), narrowed by the owner's rule: comment only where necessary.

## Where a comment is required

| Place | What it says | Example |
|---|---|---|
| Package (one per package, above `package` in its main file; `doc.go` only when it needs more than a line) | What the package owns and the rules it guarantees | `// Package ledger records money movements as balanced, append-only journal entries.` |
| Interfaces that are ports | The contract an implementation must keep | `// BankClient sends payouts. Send must be safe to repeat with the same key.` |
| Surprising behaviour | What a caller would not guess from the signature | `// Post locks accounts in ascending ID order; callers must not hold other account locks.` |
| Duties of the caller | What must happen before or after the call | `// The caller must commit tx; Post does not.` |
| Odd-looking code | Why it is written this way | `// Retry the whole function: Postgres aborted the transaction, not one statement.` |
| Workarounds | The issue that forces it | `// Workaround for golang/go#12345; remove after Go 1.28.` |
| Deprecation | `Deprecated:` paragraph with the replacement | `// Deprecated: use CreateCommand.` |
| Directives | Why a linter is silenced | `//nolint:gosec // G115: amount checked against MaxInt64 above` |

## Where a comment is not written
- Restating the name or the code: `// NewService creates a new service.`, `// increment i`.
- Exported names whose name and signature say everything: `ErrInsufficientFunds`, `(*Transfer).ID`.
- Change history, author names, dates, ticket lists. Git has them.
- Plan or phase references, review finding codes.
- Commented-out code. Delete it.
- `TODO` without an issue. Write `// TODO(#42): ...` or open an issue instead.
- Section banners (`// ---- helpers ----`). Split the file instead.

## Form
- English, full sentences, ending with a period. One short line, about 80 characters at most: keep only the why. A reason that needs more goes to `docs/`, an ADR or the commit body.
- A doc comment starts with the name it documents: `// Post records ...`.
- Link other identifiers with brackets: `[money.Amount]`, `[Service.Create]`.
- Comments stay true. Changing the code without its comment fails review.
- Generated files are never edited, including their comments.
- The form holds in every file type: SQL, YAML, Makefile and shell comments are one short line too.

## Other file types

| File | Rule |
|---|---|
| `queries.sql` | `-- name:` annotation always; one line before a query only for a locking or index reason |
| Migrations | The file name says what it does; one line only for what SQL cannot show: a lock or statement timeout, `CONCURRENTLY`, a squawk exception. River's migration stays as River ships it |
| `openapi.yaml`, `.proto` | `description` and proto comments on every operation, field and error code: they are the published API documentation |
| YAML and TOML config | Only to explain a disabled rule, an unusual value, or why a workflow runs when it does |
| Shell and Makefile | `make help` text per target; a line only for a non-obvious command |

## Enforced by tools
- `make lint-comments` (pre-push and CI): every comment, in every file type above, is one line of at most 80 characters; directives, generated code and released migrations are left out.
- `godot`: top-level comments end with a period.
- `nolintlint`: every `//nolint` names the linter and gives a reason.
- `revive` rules `package-comments` and `comment-spacings`. The `exported` rule is off: not every exported name needs a comment.
- `misspell`, `dupword`, `typos`.
