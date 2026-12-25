# Contributing

Bug reports and pull requests are welcome. For a new feature, or a change to money flows, the database schema or the public API, open an issue first so we can agree on the approach.

Report security problems privately, see [SECURITY.md](SECURITY.md).

## Set up

You need Go 1.27+, Docker, the Node.js version in `.nvmrc` for the API, SQL and commit linters, and `jq` for `make test-upgrade`.

```bash
git clone https://github.com/ndgkhoa/digital-wallet-api.git
cd digital-wallet-api
make setup    # golangci-lint binary and Git hooks; run it once, the hooks are what keep commits clean
make check    # tidy, generated code, Go, test-convention, comment and declaration linters, SQL lint, all tests with -race, govulncheck, gitleaks
make up       # Postgres, Redis, migrations and the service in Docker
make seed     # the sample users in internal/sample/data.json (0900000001 to 0900000007, one password and PIN)
make test-e2e # seeds, then runs the Bruno collection against that stack
```

`make help` lists every target. Versions Dependabot cannot see are bumped by hand together: golangci-lint in `Makefile` and `.github/workflows/ci.yml`, and the oasdiff image in `Makefile`. The stack's database passwords have local defaults; set `POSTGRES_PASSWORD`, `WALLET_OWNER_PASSWORD`, `WALLET_APP_PASSWORD` and `WALLET_READONLY_PASSWORD` in your shell or in `deploy/.env` to change them.

## Make a change

1. Create a branch from `develop`, such as `feat/transfer-fees`.
2. Read the docs for what you change (the table in `AGENTS.md`), then add a test that fails without your change.
3. Commit in small steps; the pre-commit hook formats, lints the change and checks commit messages, and the pre-push hook runs the fast checks. Before pushing, run `make check`; it is the definition of done. Some changes need more:

   | You changed | Also run |
   |---|---|
   | `api/openapi.yaml` | `make generate lint-contracts test-e2e` |
   | A migration | `make lint-sql` |
   | Anything a client calls | the Bruno collection, with a request for the change |

4. Update `docs/` and the README if behaviour or limits changed.
5. Open a pull request into `develop` and fill in the template.

Commit messages and pull request titles follow `type(scope): subject`, for example `feat(transfer): charge the configured fee`, or `type: subject` for a change to the whole repository. The rules are in [docs/code-standards.md](docs/code-standards.md), and CI checks them. Reviews use [the checklist](docs/code-review-checklist.md).
