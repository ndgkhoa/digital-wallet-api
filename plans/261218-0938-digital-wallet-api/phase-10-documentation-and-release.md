---
phase: 10
title: "Documentation and release"
status: completed
priority: P1
dependencies: [9]
---

# Phase 10: Documentation and release

## Overview
Make the repository clear to a stranger and publish the first release. Scope stops at a published, signed image; nothing is deployed.

## Requirements
- README in the format of the other repositories: badges, one-line introduction, highlights with numbers, stack, quick start, scripts, architecture and money-flow diagrams, limits, license.
- `docs/`: system architecture, ledger design (chart of accounts and every money flow as journal entries), API guide, runbook, benchmarks, ADRs for the main decisions, `docs/incidents/`.
- Bruno collection complete: every endpoint and error code, environments, run in CI.
- Release workflow: release-please pull request on `main`. On release: amd64 and arm64 image pushed to GHCR with version tags, SBOM and provenance attestations, cosign signature, trivy scan, release notes. Checked with `cosign verify`.
- The release checklist in `docs/quality-assurance.md` completed and linked from the release notes.
- `v0.1.0` first; `v1.0.0` once the upgrade test from `v0.1.0` passes.

## Carried over
- release-please workflow and configuration on `main`.

## Success criteria
- [x] A new developer runs `make up` and the Bruno collection passes, with only the README as guide.
- [x] The published image verifies with cosign and starts with Docker Compose.

## Progress
- [x] README: highlights with numbers, architecture and money-flow diagrams, risks, performance, limits, release badge
- [x] docs: system architecture, ledger design, API guide, ADRs 0006 to 0010, `docs/incidents/` with its first report
- [x] Bruno: every endpoint has a request, every code a client can cause has one; the rest listed with their Go tests in `docs/quality-assurance.md`
- [x] Release workflow: release-please on main; amd64 and arm64 to GHCR with SBOM and provenance, trivy, cosign keyless sign and verify, notes with digest and checklist
- [x] Personal data checked against Decree 356/2025 (ADR 0010), from the official text in the Official Gazette No. 18
- [x] Merge develop into main (PR #13, merge commit)
- [x] Release pull request #21, `v1.0.0` published (image digest `sha256:cad639f5…bb57`)
- [x] `cosign verify` and `docker compose up` with the published image: Bruno 66/66

## Decisions
- Release PRs need a token that starts CI (`RELEASE_PLEASE_TOKEN`), since main requires CI and a PR opened with the workflow token starts none.
- First release is `v1.0.0`, not `v0.1.0` (user's choice, 2026-12-23, after release-please proposed 1.0.0). Breaking changes now need a major version; the upgrade test in the release checklist starts with the next release, as there is none to upgrade from.
