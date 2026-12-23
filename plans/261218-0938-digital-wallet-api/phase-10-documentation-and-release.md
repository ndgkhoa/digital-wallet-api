---
phase: 10
title: "Documentation and release"
status: in-progress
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
- [ ] A new developer runs `make up` and the Bruno collection passes, with only the README as guide.
- [ ] The published image verifies with cosign and starts with Docker Compose.
