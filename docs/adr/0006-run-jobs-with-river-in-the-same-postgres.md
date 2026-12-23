# 0006. Run jobs with River in the same Postgres

- Status: accepted
- Date: 2026-12-21

## Context
A transfer, a deposit or a payment change must start work that happens later: confirm a deposit with the bank, send a payout, expire a hold, post a webhook. If the work is queued outside the transaction that caused it, a crash between commit and enqueue loses it, and a rollback after enqueue runs work for a change that never happened.

## Options
| Option | For | Against |
|---|---|---|
| A broker (Kafka, RabbitMQ) and an outbox table relayed to it | Scales past one database; many consumers | A relay to run and watch; a second system for a small team; the outbox is still needed |
| Redis-backed queue (asynq) | Fast, simple | Enqueue is outside the Postgres transaction; Redis loses data on failover |
| River, a job queue in the same Postgres | `InsertTx` in the caller's transaction is the outbox; retries, schedules, unique jobs; no new system | Jobs share the database's capacity; one Postgres is the limit |

## Decision
River in the wallet's Postgres. Jobs are inserted with `InsertTx` in the transaction that made the change, and run by `wallet worker`.

## Consequences
- A committed change always has its job; a rolled-back one never does.
- Workers compete with the API for Postgres: a worker runs 20 jobs at once by default, measured in docs/benchmarks.md, and the job table needs River's maintenance.
- Moving to a broker later means relaying the jobs table; the job kinds are named as events (`transfer.completed`) so they can become messages.
