# Testing conventions

Every test in the repository looks the same. What to test at which level is in [quality assurance](quality-assurance.md); this file says how a test is written.

Based on [Go Test Comments](https://go.dev/wiki/TestComments), [Google Go best practices: tests](https://google.github.io/styleguide/go/best-practices#tests), the [Uber Go style guide](https://github.com/uber-go/guide/blob/master/style.md#test-tables), [testify](https://github.com/stretchr/testify), and the [testing package](https://pkg.go.dev/testing) of Go 1.27.

## Files and packages

| Kind | File | Package |
|---|---|---|
| Aggregate and value rules | `transfer_test.go` | `transfer_test` (black box, through the exported API) |
| Use cases against Postgres | `service_test.go` | `transfer_test` |
| Assertions on unexported state, such as a metric or a private helper | `<subject>_internal_test.go` | `transfer` (white box, only when the black box cannot reach it; the file name shows the exception) |
| HTTP and gRPC adapters | `internal/httpapi/*_test.go` | `httpapi_test`, with `httptest` |
| Property tests | `<subject>_property_test.go` | same as the subject |
| Fuzz tests | `<subject>_fuzz_test.go`, corpus in `testdata/fuzz/` | same as the subject |
| End to end | `bruno/`, run by `make test-e2e` against the Compose stack | |
| Load and chaos | `test/load/` (k6), `test/chaos/` | |

- No `export_test.go` to reach internals. If a test needs it, the design needs another look. A retry with the same request, not a peek at internals, shows that an idempotency key was released.
- Fixtures live in `testdata/`. Helpers used by more than one package live in `internal/testkit`: `Postgres`, `EmptyPostgres` and `Database` (`AsOwner`, `FailOn`, `Heal`), `Redis`, `NewCustomer`, `NewLedger` (`Post`, `Deposit`, `Balance`, `RequireConsistent`), `NewClock`, `AuditLog`, `Webhooks`, `NoWebhookJobs` and `VND`. Each package's `fixture_test.go` holds `newFixture`, which wires the real services on its own database, and the helpers only that package needs.
- Sample users, their password and PIN come from `internal/sample/data.json`, the same data `make seed`, the Bruno environments and the k6 scenarios use; tests read them through `internal/sample` instead of writing their own. `TestSampleData_MatchesBrunoEnvironments` fails if the Bruno copies drift.

## Names
- Top-level: `Test<Subject>_<Behaviour>` with one underscore, or `Test<Subject>` alone; the subject is the type, method, function or flow under test. Examples: `TestSend_SameKeyReplaysTheFirstResult`, `TestAmount_MulBasisPoints`, `TestWithdrawalSurvivesBankTimeout`.
- Subtests describe the behaviour in lowercase words: `t.Run("same key twice moves money once", ...)`.
- Property tests: `Test<Subject>_Invariants`. Fuzz: `Fuzz<Subject>`. Benchmarks: `Benchmark<Subject>_<Case>`, using `b.Loop()`, or `b.RunParallel` when the case measures contention.
- Variables: `got` and `want`; `wantErr` for the expected error; `tests` and `tt` for tables.

## Shape

```go
func TestSend_SameKeyReplaysTheFirstResult(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice, bob := f.user(t, "0912345678", 1_000_000), f.user(t, "0987654321", 0)
	key := newKey()

	first, err := f.transfers.Send(t.Context(), send(t, alice, bob, 100_000, key))
	require.NoError(t, err)
	again, err := f.transfers.Send(t.Context(), send(t, alice, bob, 100_000, key))
	require.NoError(t, err)

	require.True(t, again.Replayed)
	require.Equal(t, first.Transfer, again.Transfer)
	require.Equal(t, int64(100_000), f.books.Balance(t, bob.wallet.AccountID))
}
```

- Arrange, act and assert are blocks separated by one blank line. One action per test.
- Table tests: a slice named `tests`, fields named (never positional), `name` first, run with `t.Run(tt.name, ...)`. Use a table only when cases differ by data; different steps mean separate subtests.

```go
tests := []struct {
	name    string
	amount  int64
	want    int64
	wantErr error
}{
	{name: "flat fee below threshold", amount: 50_000, want: 1_000},
	{name: "negative amount", amount: -1, wantErr: money.ErrNegative},
}
```

## Assertions
- testify `require` by default; `assert` only when the test should continue to report more. Argument order is testify's: expected first, then actual.
- Errors: `require.ErrorIs` or `require.ErrorAs`. `require.ErrorContains` only where there is no value to compare: errors from outside code (Postgres, a library) and configuration or constructor errors that carry only a message. Never a bare `require.Error`.
- Structs: compare whole values with `require.Equal`; for large ones, compare the fields that matter.
- Messages explain the case when the values alone do not: `require.Equal(t, want, got, "balance after refund of %d", refund)`.
- Inside a table loop, one failing case must not hide the others: use `t.Run` per case.

## Helpers and setup
- Helpers call `t.Helper()` and fail with `require`, never return errors to the test. They take `testing.TB`, or a small interface (`require.TestingT`, `Helper`, `Context`) when they must also run inside a `rapid` check, so failures shrink.
- Inside goroutines, including `b.RunParallel`, never call `require`: `FailNow` must run on the test goroutine. Return the error or call `t.Error` and return.
- Clean up with `t.Cleanup`, not `defer` in helpers. Contexts come from `t.Context()`.
- Test data comes from fixture and `testkit` helpers with safe defaults; a test sets only what matters to it.
- No shared mutable fixtures between tests. `testkit.Postgres(t)` gives each test its own migrated database; `testkit.EmptyPostgres(t)` gives one without migrations.

## Test doubles
- Prefer the real thing: real Postgres and Redis in containers, real HTTP through `httptest`.
- For ports to the outside: the bank is `internal/banksim`, a real HTTP server with faults on request; the clock is `testkit.NewClock`; webhook receivers are `httptest` servers. Anything smaller is a hand-written fake type in the test file that needs it, such as the `expirer` of the hold expiry job. No generated mocks and no call-order expectations: tests check results and state, not which methods ran.
- Time: `platform/clock` fake for business time; `testing/synctest` for code that waits on timers.

## Parallelism, time and flakiness
- Tests call `t.Parallel()` unless they change process-wide state (`t.Setenv`, Gin's mode). Each Postgres test has its own database, so they run in parallel too.
- No `time.Sleep` to wait for something. Use the fake clock, `synctest`, `require.Eventually` with a deadline, or a channel the test closes.
- A package that starts and stops its own goroutines verifies leaks with `goleak` in `TestMain`, as `platform/httpserver` does. Packages whose tests run River, testcontainers or a pgx pool leave it out: those libraries keep background goroutines that goleak would report.
- `make test` runs with `-shuffle=on`, so a test that depends on another's order fails; rerun a failure with the printed `-test.shuffle` seed.
- A flaky test is a bug: fix it or delete it the same day; never retry it in CI.
- `go test -short` skips container tests for a quick loop; CI never uses `-short`.

## Enforced by tools
- `golangci-lint`: `testpackage` (test files are `_test` packages unless named `*_internal_test.go`), `thelper` (helpers call `t.Helper` and take `tb testing.TB`), `testifylint`, and `forbidigo` (no bare `require.Error`).
- `make lint-tests`: one underscore in test names, and tables are named `tests` and run with `t.Run`.
- Both run in the pre-commit hook and in CI; the rest of this file is checked in review.

## Coverage of a change
- New behaviour: at least one test for the success path and one per documented error.
- A bug fix: a test that failed before the fix, named after the behaviour.
- Every error code in `openapi.yaml` is reached by an end-to-end test or a Bruno request.
