# Quality assurance

Quality assurance (QA) is the process that stops defects from being made. Quality control (QC) is the checking that finds the ones that got through. Both apply from the first commit.

## QA: how work is done

### Definition of ready
A task starts only when:
- [ ] The behaviour is written as examples, including what happens on retry, timeout and concurrent use.
- [ ] Affected money flows are drawn as journal entries (which accounts, which direction, which state).
- [ ] The API or proto change is sketched, with error codes.
- [ ] Open questions are answered or listed in the plan.

### Definition of done
A change is done only when:
- [ ] It follows [code standards](code-standards.md) and passes [the review checklist](code-review-checklist.md).
- [ ] Tests exist at the right level (see the test strategy below) and fail without the change.
- [ ] `make check` is green locally and every CI job is green.
- [ ] `openapi.yaml`, protos, Bruno, README and `docs/` (with `docs/configuration.md`) are updated in the same pull request.
- [ ] Metrics, logs and alerts cover the new failure modes.
- [ ] The commit history is clean: conventional, scoped, one change per commit.

### Test strategy

| Level | Scope | Tools | Runs |
|---|---|---|---|
| Unit | Pure functions: money maths, fee rules, state machines, parsers | testing, testify | Every commit |
| Property | Ledger invariants under random operations | rapid | Every commit |
| Integration | One domain against real Postgres and Redis | testcontainers | Every pull request |
| Contract | HTTP and gRPC against the spec: every status code in the spec is reached | Bruno, buf, kin-openapi response validation | Every pull request |
| End to end | Whole stack in Docker Compose with the bank simulator | Bruno collection | Every pull request |
| Concurrency | Many goroutines on one account; the invariant checker after | go test -race | Every pull request |
| Fault | SIGKILL of the service and the worker, a Postgres restart and the bank cut off, under transfers, withdrawals and deposits; then `wallet verify --simulator` and every acknowledged transfer checked (`make chaos`) | k6, Toxiproxy, `test/chaos/run.sh`; bank timeouts and lost replies also in Go tests | Nightly, ten runs on a pull request labelled `chaos`, and before release |
| Load | Steady transfers, a spike, one merchant paid by everyone, withdrawals beside deposits called back twice and late; thresholds are the objectives; `wallet verify` after (`make load LOAD_SCENARIO=…`) | k6 | Before release, and on a pull request labelled `load-test` |
| Fuzz | Settlement file parser, basis-point arithmetic | go test -fuzz, ten minutes a target | Nightly |

Coverage is reported to Codecov. Targets: 80% overall, 90% for `ledger`, `transfer`, `hold` and `funding`. A coverage number never replaces the invariant tests.

### Automated gates

Pull requests cannot merge until all of these pass:

| Gate | Checks |
|---|---|
| `commits` | Every commit message and the PR title (commitlint) |
| `lint-go` | golangci-lint, `go mod tidy -diff`, generated code has no diff |
| `lint-contracts` | Spectral on OpenAPI, `oasdiff breaking` and `buf breaking` against `main`, `buf lint` |
| `lint-sql` | squawk on the migrations, `sqlc diff` (generated queries current) |
| `lint-repo` | hadolint, actionlint, zizmor, shellcheck, typos |
| `test` | Unit, property and integration tests with `-race`, coverage upload |
| `e2e` | Compose stack, migrations from empty, Bruno collection |
| `security` | govulncheck, gitleaks, trivy filesystem scan |
| `build` | Docker image builds for amd64 and arm64; trivy image scan, no high or critical findings |

Local hooks (lefthook) run formatting, the fast linters and commitlint before each commit, so CI rarely fails on style.

## QC: checking the product

### Error codes in the Bruno collection
Every endpoint has a request, and every code in [error codes](error-codes.md) has one that produces it, except those an outside client cannot cause on demand; Go tests cover these:

| Code | Why not in Bruno | Covered by |
|---|---|---|
| `wallet_frozen` | no API freezes a wallet yet | `internal/transfer/service_test.go`, `internal/hold/service_test.go` |
| `idempotency_key_in_progress` | needs two requests with one key at the same instant | `internal/idempotency/keys_test.go`, `internal/transfer/concurrency_test.go` |
| `second_operator_required` | needs a settlement break, made from a bank file | `internal/reconcile/operations_test.go`, `internal/httpapi/reconcile_handlers_test.go` |
| `capture_exceeds_hold`, `webhook_endpoint_limit` | gRPC; `bru` cannot call gRPC in CI | `internal/hold/service_test.go`, `internal/grpcapi/webhooks_test.go` |
| `service_unavailable`, `internal_error` | need a dependency down or a bug | `internal/httpapi/error_codes_internal_test.go`, `internal/grpcapi/server_test.go` |

The gRPC requests in `payments/` and `webhooks/` run in the Bruno app with the merchant's certificate.

### Money scenarios
Run on every pull request by each domain package's tests against Postgres. Each ends with the ledger's invariant check, `testkit.Ledger.RequireConsistent`: every entry balances and every wallet balance equals the sum of its postings.

| # | Scenario | Expected |
|---|---|---|
| 1 | Transfer with enough balance | Both balances change by the amount; fee to the fee account |
| 2 | Transfer more than the available balance | 422 `insufficient_funds`, nothing posted |
| 3 | Same request twice with the same key | One transfer, same response twice |
| 4 | Same key with a different amount | 422 `idempotency_key_reused` |
| 5 | 200 concurrent transfers out of one wallet | Exactly the affordable ones succeed; no negative balance |
| 6 | Two users transfer to each other at the same time, many times | No deadlock errors reach the client |
| 7 | Monthly limit reached | 422 `limit_exceeded` at the right total |
| 8 | Deposit, bank confirms | Balance rises once |
| 9 | Deposit, bank callback arrives twice | Balance rises once |
| 10 | Withdrawal, bank times out | Stays `processing`; status check later settles it, paid once |
| 11 | Withdrawal, bank rejects after the hold | Hold released, balance restored |
| 12 | Hold, partial capture, release the rest | Captured amount moves; the rest returns |
| 13 | Hold expires | Released by the worker; event sent |
| 14 | Refund more than was captured | 422, nothing posted |
| 15 | Process killed during a transfer | After restart: either fully posted or not at all |
| 16 | Settlement file with a missing, an extra and a wrong amount | Three breaks, each with a reason |
| 17 | Wrong PIN five times | PIN locked; audit record written (`TestService_AuditsWhatHappensToAnAccount`) |
| 18 | User A reads user B's wallet | 404 |

### Release checklist
Before merging the release pull request:
- [ ] All gates green on `develop`, including nightly fault, fuzz and full-history secret scans from the last 24 hours.
- [ ] k6 run on the release candidate meets the latency objectives in `docs/service-level-objectives.md` and the numbers are added to the release notes.
- [ ] Upgrade test: start the previous release with data, run the new migrations, run the new image beside the old one, then the Bruno collection. Nothing fails.
- [ ] Backup and restore: dump, restore into an empty database, the invariant checker passes.
- [ ] trivy finds no high or critical issue in the image; govulncheck is clean.
- [ ] CHANGELOG reads well for an outsider; breaking changes have upgrade notes.
- [ ] README, runbook, `docs/configuration.md` and `.env.example` match the release.
- [ ] The personal-data table in `docs/security-and-data-protection.md` matches the schema, and its check against Decree 356/2025 is recorded in an ADR.

After the release workflow:
- [ ] The tag, GitHub release, image and signature exist; `cosign verify` passes for the published digest.
- [ ] `docker compose up` with the published image passes the Bruno smoke folder.

### Defects
- Every bug gets a failing test before the fix.
- Money bugs and security bugs get a write-up in `docs/incidents/` from [the template](templates/incident-report.md): what happened, why tests missed it, what now prevents it.
- A bug in a released version is fixed on `develop` and released as a patch; there is no hot-fixing of tags.
