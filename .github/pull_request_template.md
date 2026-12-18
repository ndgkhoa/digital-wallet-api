<!--
Title: type(scope): subject   e.g.  feat(transfer): charge the configured fee
A change to the whole repository has no scope: ci: add the release workflow
Types and scopes: docs/code-standards.md
Name the change by its content. No "phase" or plan references in title, branch or commits.
-->

## What & Why
<!-- What changes, and which problem does it solve? -->
- Summary:
- Refs: #

## Type of change
- [ ] feat — new feature
- [ ] fix — bug fix
- [ ] perf — performance
- [ ] refactor — no behaviour change
- [ ] test — tests only
- [ ] docs — docs only
- [ ] build / ci / chore — tooling

## Risk
<!-- What breaks if this is wrong? Delete lines that do not apply. -->
- Money flows or journal entries:
- Migrations and the previous release running beside this one:
- Public API or webhook payloads:
- Personal data:

## How tested
<!-- Commands run and what they showed. For a bug fix: the test that failed before. -->
-

## Checklist
- [ ] `make check` passes
- [ ] `make generate` leaves no diff; `make lint-contracts` and `make lint-sql` pass if the API or a migration changed
- [ ] Bruno requests added or updated for API changes; `make test-e2e` passes
- [ ] Error codes, `docs/` and the README match the new behaviour
- [ ] Reviewed against `docs/code-review-checklist.md`
- [ ] No secrets or personal data committed

## Notes for reviewer
<!-- Trade-offs, follow-ups, where to look first. -->
-
