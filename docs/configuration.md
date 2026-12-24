# Configuration

Every setting is an environment variable, read and validated at start-up by `internal/app/config.go`; an invalid value stops the process. `TestConfigurationDocs_ListEveryVariable` fails if a variable is missing here. `.env.example` holds only what a local run needs.

Required: **R** for `wallet serve` and `wallet worker`, **M** for `wallet migrate`.

## General
| Variable | Default | Meaning |
|---|---|---|
| `WALLET_ENV` | `local` | `local`, `test`, `staging` or `production`; staging and production refuse the local keys, and `wallet seed` runs only in local and test |
| `WALLET_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error`; can change at run time on the admin port |
| `WALLET_BUSINESS_TIMEZONE` | `Asia/Ho_Chi_Minh` | time zone of business days and months |
| `WALLET_PRIVACY_POLICY_VERSION` | `2026-01` | version a user must accept to register |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | empty | OTLP endpoint for traces of `serve` and `worker`; empty turns tracing off. `make up-observability` points it at the collector |

## HTTP
| Variable | Default | Meaning |
|---|---|---|
| `WALLET_HTTP_ADDR` | `:8080` | public API address |
| `WALLET_ADMIN_ADDR` | `:8081` | health, readiness, metrics and log level; keep it private |
| `WALLET_HTTP_READ_HEADER_TIMEOUT` | `5s` | time to read request headers |
| `WALLET_HTTP_READ_TIMEOUT` | `10s` | time to read a whole request |
| `WALLET_HTTP_WRITE_TIMEOUT` | `15s` | time to write a response; longer than the request timeout |
| `WALLET_HTTP_IDLE_TIMEOUT` | `120s` | keep-alive idle time |
| `WALLET_HTTP_REQUEST_TIMEOUT` | `10s` | deadline of each request's work |
| `WALLET_HTTP_SHUTDOWN_TIMEOUT` | `25s` | time for requests in flight to finish on SIGTERM |
| `WALLET_HTTP_MAX_HEADER_BYTES` | `8192` | largest request header |
| `WALLET_HTTP_BODY_LIMIT` | `65536` | largest request body, in bytes |
| `WALLET_HTTP_TRUSTED_PROXIES` | empty | comma-separated CIDRs whose `X-Forwarded-For` is trusted |

## Database
| Variable | Default | Meaning |
|---|---|---|
| `WALLET_DB_URL` | **R** | Postgres URL of the `wallet_app` role |
| `WALLET_DB_MIGRATE_URL` | **M** | Postgres URL of the `wallet_owner` role, which may change the schema |
| `WALLET_DB_MAX_CONNS` | `20` | pool size |
| `WALLET_DB_CONNECT_TIMEOUT` | `5s` | time to open a connection |
| `WALLET_DB_STATEMENT_TIMEOUT` | `5s` | longest statement |
| `WALLET_DB_LOCK_TIMEOUT` | `2s` | longest wait for a lock |
| `WALLET_DB_IDLE_IN_TX_SESSION_TIMEOUT` | `10s` | longest idle time inside a transaction |

## Redis
| Variable | Default | Meaning |
|---|---|---|
| `WALLET_REDIS_URL` | **R** for serve | Redis URL; holds only rate limits |
| `WALLET_REDIS_DIAL_TIMEOUT` | `2s` | time to connect |
| `WALLET_REDIS_READ_TIMEOUT` | `500ms` | time to read a reply |
| `WALLET_REDIS_WRITE_TIMEOUT` | `500ms` | time to send a command |
| `WALLET_REDIS_POOL_TIMEOUT` | `1s` | wait for a free connection |

## Authentication
| Variable | Default | Meaning |
|---|---|---|
| `WALLET_AUTH_ISSUER` | `digital-wallet-api` | `iss` of access tokens |
| `WALLET_AUTH_AUDIENCE` | `digital-wallet-api` | `aud` of access tokens |
| `WALLET_AUTH_ACCESS_TOKEN_TTL` | `15m` | access token lifetime |
| `WALLET_AUTH_SESSION_TTL` | `720h` | session lifetime, fixed from login |
| `WALLET_AUTH_SIGNING_KEYS` | **R** for serve | `key-ID:base64` pairs from `wallet keygen`, comma-separated; old keys stay while their tokens expire |
| `WALLET_AUTH_ACTIVE_KEY_ID` | **R** for serve | key that signs new tokens |
| `WALLET_AUTH_PIN_KEYS` | **R** for serve | PIN pepper keys, same format |
| `WALLET_AUTH_PIN_ACTIVE_KEY_ID` | **R** for serve | key that peppers new PINs |

## Money
| Variable | Default | Meaning |
|---|---|---|
| `WALLET_MAX_AMOUNT` | `1000000000000` | largest amount the API accepts, in VND |
| `WALLET_IDEMPOTENCY_LEASE` | `30s` | how long a request holds its key; longer than the request timeout |
| `WALLET_TRANSFER_FEE_FLAT` | `0` | flat fee per transfer, in VND |
| `WALLET_TRANSFER_FEE_BPS` | `0` | percentage fee in basis points; set this or the flat fee |
| `WALLET_TRANSFER_FEE_MIN` | `0` | smallest percentage fee, in VND |
| `WALLET_TRANSFER_FEE_MAX` | `0` | largest percentage fee, in VND; 0 means no cap |
| `WALLET_LIMIT_PER_TRANSFER` | `20000000` | most one transfer, withdrawal or approved payment may take, in VND |
| `WALLET_LIMIT_DAILY` | `50000000` | most taken by transfers, withdrawals and payments still held per business day |
| `WALLET_LIMIT_MONTHLY` | `100000000` | most sent per business month, the State Bank cap for e-wallets |

## Bank
| Variable | Default | Meaning |
|---|---|---|
| `WALLET_BANK_URL` | **R** | base URL of the bank API; its timeouts, retries and breaker are fixed by `bank.Defaults` (see `docs/timeouts-and-failure-modes.md`) |
| `WALLET_BANK_CALLBACK_SECRET` | **R** for serve | shared HMAC secret of the bank's callbacks, at least 32 bytes |
| `WALLET_BANK_ACCOUNT_KEYS` | **R** | `key-ID:base64` pairs of 32-byte AES keys that encrypt bank account numbers, comma-separated; old keys stay to read old withdrawals |
| `WALLET_BANK_ACCOUNT_ACTIVE_KEY_ID` | **R** | key that encrypts new account numbers |
| `WALLET_BANK_ACCOUNT_LOOKUP_KEY` | **R** | base64 32-byte HMAC key for finding equal account numbers; never rotated; staging and production refuse the all-zero local keys |

## gRPC
| Variable | Default | Meaning |
|---|---|---|
| `WALLET_GRPC_ADDR` | `:9090` | internal `wallet.v1.PaymentService` and `wallet.v1.WebhookService` address, TLS 1.3 only |
| `WALLET_GRPC_TLS_CERT` | **R** for serve | PEM certificate of the gRPC server |
| `WALLET_GRPC_TLS_KEY` | **R** for serve | PEM key of the gRPC server |
| `WALLET_GRPC_CLIENT_CA` | **R** for serve | PEM CA that signs merchants' client certificates; a caller without one is refused at the handshake. `make certs` writes local ones to `deploy/certs` |

## Webhooks
| Variable | Default | Meaning |
|---|---|---|
| `WALLET_WEBHOOK_SECRET_KEYS` | **R** | `key-ID:base64` pairs of 32-byte AES keys that seal merchants' webhook signing secrets, comma-separated; old keys stay to read old endpoints; staging and production refuse the all-zero local key |
| `WALLET_WEBHOOK_SECRET_ACTIVE_KEY_ID` | **R** | key that seals new secrets |
| `WALLET_WEBHOOK_ALLOW_PRIVATE_NETWORKS` | `false` | lets endpoints use plain http and private, loopback or link-local addresses; refused outside `local` and `test` |

## Worker
| Variable | Default | Meaning |
|---|---|---|
| `WALLET_WORKER_CONCURRENCY` | `20` | jobs one `wallet worker` runs at once; River fetches at most this many every 100 ms, so it also caps jobs a second |
| `WALLET_WORKER_SOFT_STOP_TIMEOUT` | `20s` | time running jobs may finish on SIGTERM |
