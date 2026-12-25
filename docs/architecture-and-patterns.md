# Architecture and patterns

How the code is shaped, so every domain looks the same. [Code standards](code-standards.md) say how to write a line; this file says where it goes and which pattern it uses.

## Object-oriented design in Go

Go has no classes or inheritance. We still design with objects, the Go way:

| Principle | How we apply it |
|---|---|
| Encapsulation | Domain types keep fields unexported. State changes only through methods that check the rules: `transfer.Complete()`, never `t.Status = "completed"`. |
| Valid on creation | A constructor returns `(T, error)` and rejects invalid input: `money.New(minor, currency)`. A value that exists is valid. |
| Composition over inheritance | Structs hold other structs as fields. Embedding only where a library asks for it (`river.WorkerDefaults`, `river.MiddlewareDefaults`, `jwt.RegisteredClaims`) and in generated code, never to reuse behaviour. |
| Polymorphism | Small interfaces (one to three methods) declared where they are used: `FeePolicy`, `BankLookup`, `Clock`. |
| Single responsibility | One type, one reason to change: the aggregate holds rules, the repository holds SQL, the service holds the order of steps, the handler holds HTTP. |
| Dependency inversion | A service depends on interfaces for things outside the process (bank, clock, event publisher) and on concrete types for our own code. |

## Layers in each domain

```
adapters        httpapi, grpcapi, River workers       decode, authorise caller, call service, encode
application     <domain>/service.go                   one method per use case; transaction boundary
domain model    <domain>/<aggregate>.go, errors.go     rules and state transitions; no I/O
persistence     <domain>/repository.go, store/         maps rows to domain types; only place with SQL
platform        internal/platform/*                    database, telemetry, clock, ids
```

Dependencies point down. The domain model imports nothing but `money`, `platform/clock` types, the value types `identity` shares (`Actor`, `Wallet`, `WalletRef`, `Role`) and the standard library. Each domain reads and writes only its own tables; it reaches another domain's data through that domain's exported API, such as `identity.Staff.ActiveRole` or `funding.Settled`. One exception: the invariant checks of `wallet verify` (`transfer.KeyMismatches`, `funding.KeyMismatches`) join their table with `idempotency_keys` in one read-only query, because both sides must come from one snapshot and millions of IDs cannot page through two APIs.

## Same files in every domain

```
internal/transfer/
  transfer.go           aggregate: Transfer, its states and methods
  errors.go             domain errors
  fee.go                FeePolicy interface and its strategies
  service.go            Service and its use cases
  repository.go         Repository: load and save aggregates
  queries.sql           sqlc input
  store/                sqlc output, never edited
  events.go             domain events this package emits
  transfer_test.go      aggregate rules, no database
  service_test.go       use cases against real Postgres
```

A domain that does not need one of these files leaves it out. It never adds a different kind of file without updating this list.

A domain whose use cases sit on both sides of a job queue splits its service by side, one file each. `funding` has `deposit.go` and `withdrawals.go` for requests, `payouts.go` for what workers run, `inbox.go` for partner callbacks stored before a job acts on them, `bank.go` for the bank port and what crossed the bank by our books, and `bank_account.go` for the cipher of a sensitive field.

`webhook` adds `sender.go` for the HTTP client that signs and posts, apart from the service that records deliveries.

A service whose use cases serve different callers or concerns gives each group a file named after it: `transfer/quote.go`; `hold/approvals.go` for the customer's side of a payment; in `identity`, `session.go`, `transaction_pin.go`, `privacy.go`, `merchant.go`, `wallet.go` and `wallet_freeze.go`. Value objects and secrets have their own files: `identity/actor.go`, `phone_number.go`, `password_hasher.go`, `pin_hasher.go`, `common_secrets.go`; `ledger/account.go`, `entry.go`, `statement.go`.

`reconcile` keeps the parts it can prove without a database in their own files: `settlement_file.go` parses the bank's file and `matching.go` pairs lines with ledger records as pure functions, so fuzz and property tests reach them directly. `settlement_break.go` is the aggregate, `service.go` imports files and runs a date, and `operations.go` holds what operators do to a break.

## Patterns we use

| Pattern | Problem it solves | Where | Rule |
|---|---|---|---|
| **Aggregate** (DDD) | Rules spread over handlers and SQL | `Transfer`, `Withdrawal`, `Hold`, `Account` | Only the aggregate changes its state. One aggregate per transaction, except the ledger posting that goes with it. |
| **Value object** | Amounts mixed across currencies, overflows | `money.Amount`, `identity.PhoneNumber`; one key rule in `idempotency.ValidKey` | Immutable; operations return new values; compared by value. |
| **State machine** (State pattern) | Illegal status jumps | Withdrawal and settlement break in table form (`open` → `pending_approval` → `resolved`, or back to `open`); hold in guarded methods | A table aggregate checks `transition(to)` against its table, matched by a database `check`. A hold has partial captures and refunds, so each method (`approve`, `capture`, `release`, `refund`) checks its own state. A transfer has no transitions: it is created completed or rejected. |
| **Repository** | sqlc row types leaking into the domain | `<domain>/repository.go` | Takes and returns domain types. sqlc types never leave this file. Has `WithTx(tx)` returning a repository bound to the transaction. |
| **Unit of work** | Several writes that must commit together | `platform/postgres.InTx` | The service opens it; repositories and `ledger.Post` join it. Retries the whole function on serialization failure. |
| **Application service** | Use case logic in handlers | `<domain>/service.go` | One exported method per use case. Takes a command struct and the actor; returns a domain result. |
| **Command object** | Long parameter lists, validation in many places | `transfer.SendCommand`, `hold.CreateCommand`, `funding.WithdrawCommand` | Plain struct per use case. The service checks it first with an unexported `validate`, given limits from configuration; a command whose rules belong to the aggregate or a value type leaves it out. |
| **Strategy** | Fee rules that differ by product | `transfer.FeePolicy`: `FlatFee`, `PercentageFee` | Chosen by configuration at start-up with `NewFeePolicy`, not by `if` chains in the service. Limits are one configured `limits.Checker`. |
| **Domain events + transactional outbox** | Side effects lost or sent for rolled-back changes | `events.go`, River `InsertTx`; `hold.Events` → `webhook_deliveries` | Events are recorded inside the transaction; workers deliver them after commit. A payment change writes one delivery row per endpoint and its job in the payment's transaction. |
| **Ports and adapters** | Outside systems shaping our core | `funding.BankLookup`, `funding.BankPayouts`, `reconcile.SettlementFiles` ports; `internal/bank` HTTP adapter; `internal/banksim` behind it in tests | The domain defines the port with only the calls it makes, in its own types and errors (`funding.BankTransaction`, `PayoutOrder`, `ErrBankUnavailable`; `reconcile.ErrFileNotFound`). `internal/bank` implements it and alone knows the bank's wire format; no domain imports it. |
| **Decorator / middleware chain** | Cross-cutting concerns repeated per handler | Gin, gRPC and River middleware; bank client wrapped with retry, circuit breaker and tracing | Each concern one middleware; order set in one place in `app`. |
| **Idempotency key** | Client retries moving money twice | `internal/idempotency` | Claimed in its own short transaction before the work, so a second request with the key gets 409 while the first runs. Completed in the same transaction as the change, storing the result's ID. A domain error is stored and replayed; any other error releases the key; a claim left by a crash expires. The package stores IDs and codes, never domain types. |
| **Retry with backoff, circuit breaker** | Bank slow or down | `internal/bank` | Retries only calls that carry our idempotency key; one breaker for every bank call. |
| **Inbox** | Partner callbacks lost, repeated or slow to process | `funding.Inbox`, table `bank_callbacks` | Verify the signature, store the callback once and answer at once; a job confirms it with the bank before money moves. |
| **Factory function** | Construction with checks | `NewService(deps Deps) (*Service, error)` | Required dependencies in a `Deps` struct; returns an error if one is missing. |
| **Composition root** | Hidden wiring, globals | `internal/app` | The only place that calls constructors of several packages. No DI container, no `init()` wiring. |
| **Test helpers** | Unreadable test setup | `internal/testkit` | `testkit.NewCustomer(t, identity, phone)`, `books.Deposit(t, account, 500_000)`, `database.FailOn(t, "INSERT", table)`; only in tests. |

## Patterns we do not use

| Pattern | Why not |
|---|---|
| Inheritance-style base structs | Go has none; embedding to fake it hides behaviour. Use composition. |
| Generic repository (`Repository[T]`) | Every aggregate loads and locks differently; a generic one ends up as a leaky query builder. |
| Singleton, global registries | Hidden state, hard tests. The composition root passes what is needed. |
| DI container (wire, fx) | Wiring fits in one readable file; a container adds magic for no gain at this size. |
| Interface for every struct | An interface with one implementation is noise. Add it when a second implementation or an outside dependency appears. |
| Event sourcing | The ledger is already append-only; rebuilding every aggregate from events adds cost without a need here. |
| CQRS with separate databases | One Postgres is enough. Read models are plain queries. |

## Example: the shape of a use case

`transfer.Service.Send`, as it is:

```go
func (s *Service) Send(ctx context.Context, cmd SendCommand) (Result, error) {
	if err := cmd.validate(s.cfg.MaxAmount); err != nil {
		return Result{}, err
	}
	if err := s.deps.Identity.VerifyPIN(ctx, cmd.SenderID, cmd.PIN); err != nil {
		return Result{}, err
	}
	claim, err := s.deps.Keys.Claim(ctx, idempotency.Request{
		UserID: cmd.SenderID, Key: cmd.IdempotencyKey, Operation: operation, Fingerprint: cmd.fingerprint(),
	})
	if err != nil {
		return Result{}, err
	}
	if claim.Replay != nil {
		return s.replay(ctx, *claim.Replay)
	}
	draft, err := s.send(ctx, *claim.Lease, cmd)
	if err == nil {
		return Result{Transfer: draft}, nil
	}
	if code, ok := rejectionCode(err); ok {
		return Result{}, errors.Join(err, s.reject(ctx, *claim.Lease, draft, code))
	}
	return Result{}, errors.Join(err, s.deps.Keys.Release(context.WithoutCancel(ctx), *claim.Lease))
}
```

Validate the command, then the PIN; claim the key in its own short transaction (`ErrInProgress` → 409, `ErrReused` → 422) and replay a finished one from what it stored. `send` builds the transfer and its ledger entry, then opens one unit of work: lock the accounts, check wallet statuses and limits, post the entry, save the transfer, record its event for the outbox, and finish the key, all in that transaction. A domain refusal is stored as a rejection so a retry replays it; any other error releases the key, even if the request's context is gone.
