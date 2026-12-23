# 0002. Define the HTTP API in OpenAPI and serve it with Gin

- Status: accepted
- Date: 2026-12-18

## Context
The API is the product for wallet apps and merchants. Its contract must be reviewed before code, checked for breaking changes, validated on every request and published for clients.

## Options
| Option | For | Against |
|---|---|---|
| Handlers first, document generated from code | Fast to start | Contract drifts; review happens after the fact |
| OpenAPI first with oapi-codegen strict server on Gin | One source of truth; typed handlers; request validation from the same file | Generated code and a codegen step |
| OpenAPI first on chi or net/http | Smaller dependency | Gin is the most used Go framework, which matters for a learning project |

## Decision
`api/openapi.yaml` is written first. oapi-codegen generates a strict Gin server; every request is validated against the document before a handler runs, and the validated body is reused rather than decoded again.

## Consequences
- Spectral and oasdiff check the document in CI; Bruno requests exercise it.
- Handlers never read `gin.Context` bodies themselves.
- Generated code is committed and checked for drift.
