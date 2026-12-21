---
phase: 3
title: "Identity and access"
status: in-progress
priority: P1
dependencies: [1]
---

# Phase 03: Identity and access

## Overview
Users, sessions and roles, so every money endpoint knows who is calling and what they own.

## Requirements
- Register with phone number and password; each user gets one VND wallet, a liability account in the ledger.
- Login returns a short-lived access token (EdDSA JWT, 15 minutes) and a rotating refresh token stored hashed. Reusing an old refresh token revokes the whole session family.
- Transaction PIN set separately, hashed with argon2id. Five wrong attempts lock it for a while. Transfers and withdrawals require it.
- Roles: `customer`, `support` (read only), `operator` (reconciliation; manual adjustments need a second operator), `admin`.
- Authorization in the domain: each service call receives the actor and checks ownership. Other users' resources return 404.
- Rate limits with redis_rate: login and PIN per user and per IP; money endpoints per user. Login, refresh and PIN fail closed when Redis is down; other routes fail open.
- Consent to the privacy policy recorded at registration with its version; `GET /v1/me/export`; account closure that pseudonymises the profile.
- Wallet limits in configuration: per transaction, per business day, per business month, as in `docs/business-rules.md`. The default monthly limit of 100,000,000 VND follows the current State Bank rules; confirm against the latest circular before release.

## Carried over
- Admin read API for the ledger: account, balance and postings with cursor pagination, for staff roles only.
- Redis client in `platform/redis`, Redis 8 in compose, and the fail-closed and fail-open behaviour from `docs/timeouts-and-failure-modes.md`.
- `wallet seed` with customers, a merchant and one user per staff role.
- Turn `oas3-unused-component` back on in `vacuum-ruleset.yaml` once the first operation exists.

## Implementation steps
1. Schema, queries, password and PIN hashing with parameters from RFC 9106.
2. Token issuing and checking with every parser option; key rotation by `kid`.
3. Gin auth middleware and the actor in the context. The gRPC equivalent comes in phase 06.
4. OpenAPI for auth and profile; Bruno requests with tests.
5. Tests: brute force, refresh reuse, expired and tampered tokens, cross-user access on every endpoint.

## Progress (2026-12-19, PR #3)
- Done: registration with consent, login, refresh rotation with reuse revocation, logout, `/v1/me`; argon2id; EdDSA tokens with `kid` rotation and `wallet keygen`; spec-driven auth with `x-roles`; Redis rate limits (fail closed for credentials); transaction PIN with lockout; export and closure; admin ledger read API with cursor pagination; `wallet seed`; Redis 8 in compose; Bruno flows.
- Code review 2026-12-21: 1 important + 1 medium + 2 nits fixed (closed-account token gave 500; PIN hash kept on closure; Bearer case; 503 wording). Report: `plans/reports/code-review-261221-0837-identity-and-access-report.md`.
- Moved to phase 04, where they are first used: wallet limits per transaction, day and month; per-user limits on money endpoints; PIN check on money endpoints (`identity.VerifyPIN` is ready).

## Success criteria
- [x] Every operation in `openapi.yaml` declares its security and roles. A test walks the spec and checks that unauthenticated calls get 401.
- [x] No token, password or PIN appears in logs. A test captures logs and searches for them.
