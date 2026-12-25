# Versioning and compatibility

The service is versioned with [Semantic Versioning](https://semver.org/). release-please reads the commit types and proposes the next version.

release-please also sets `info.version` in `api/openapi.yaml` (the line marked `x-release-please-version`), so the contract names the release it ships with.

Each release publishes the image as `ghcr.io/ndgkhoa/digital-wallet-api:<version>` (`1.2.3`), `:<major>.<minor>` (`1.2`) and `:<major>` (`1`), plus `sha-<commit>`. Deploy by version or digest; the shorter tags follow the newest release of that line for those who choose to.

## What each number means

| Bump | When |
|---|---|
| Major | A breaking change to anything others depend on: the HTTP API (`/v1` → `/v2`), the gRPC package (`wallet.v1` → `wallet.v2`), webhook payloads, environment variables removed or renamed, a migration that needs downtime |
| Minor | A new endpoint, field, event, error code or configuration with a safe default |
| Patch | Fixes and internal changes with no visible contract change |

## Contracts
- **Additive changes only** within a version: new optional request fields, new response fields, new endpoints, new enum values. Clients must ignore unknown fields and handle unknown enum values; the API guide says so.
- **Breaking** includes: removing or renaming a field, making an optional field required, changing a type or format, changing the meaning of a status code or error code.
- A deliberate exception to the breaking check goes in `api/oasdiff-ignore.txt`, one line per change with its reason. Tightening what registration accepts (15-character passwords) is one: existing users, sessions and logins are untouched, so it ships as a fix, not a major version.
- `buf breaking` checks the protos against the base branch of the pull request; an OpenAPI diff check (`oasdiff breaking`) does the same for `openapi.yaml`. Both run in CI. `api/oasdiff-levels.txt` lowers the two oasdiff rules that call a new response field breaking, because clients must ignore unknown fields; problem details stay open to extension members, as RFC 9457 allows.
- Webhook events carry `type`; a breaking payload change ships as a new type (`payment.captured.v2`), sent beside the old one during the deprecation period.

## Deprecation
- Mark it in the contract (`deprecated: true` in OpenAPI, `deprecated = true` in proto) and in the changelog.
- Responses of a deprecated endpoint carry the `Deprecation` header ([RFC 9745](https://www.rfc-editor.org/rfc/rfc9745)) and `Sunset` ([RFC 8594](https://www.rfc-editor.org/rfc/rfc8594)).
- Keep it working for at least 90 days and two minor releases, then remove it in the next major version.

## Database and rolling upgrades
- Version N and N+1 of the app run against the same schema during a rolling upgrade. Migrations follow expand, migrate, contract over separate releases (see the SQL rules in [code standards](code-standards.md)).
- Migrations are forward-only. A rollback means deploying the previous image, which must still work with the new schema.
- A release that adds a River job kind rolls out `wallet worker` before `wallet serve`, so no job is inserted that no running worker knows. Job kinds and their arguments are never renamed once released.
- The upgrade test in the [release checklist](quality-assurance.md#release-checklist) runs the previous release beside the new one on the new schema before every release.
