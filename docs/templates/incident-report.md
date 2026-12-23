# YYYY-MM-DD: short description

Copy to `docs/incidents/YYYY-MM-DD-short-description.md`. Blameless: describe what the system and the process allowed, not who made a mistake.

- Severity: SEV1 (money wrong or lost, personal data exposed) | SEV2 (feature down) | SEV3 (degraded)
- Duration: start to end, in business time
- Impact: users affected, requests failed, money at risk and money actually wrong
- Personal data involved: no | yes, with what was notified, to whom and when. Sensitive data exposed or lost (ADR 0010) is notified to the personal data protection authority and to each affected user within 72 hours of finding it, with what Article 28(1) of Decree 356/2025 lists.

## Timeline
| Time | Event |
|---|---|
| | Detected by ... |

## Root cause
The chain of causes, down to the one we can fix.

## What went well, what did not
-

## Actions
| Action | Type (prevent, detect, mitigate) | Issue |
|---|---|---|
| A test that reproduces the failure | prevent | #
