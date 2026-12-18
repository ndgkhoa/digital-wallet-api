# Security

## Supported versions

Only the latest release gets security fixes.

## Report a vulnerability

Please do not open a public issue. [Report it privately on GitHub](https://github.com/ndgkhoa/digital-wallet-api/security/advisories/new) with the version, the steps to reproduce it and what an attacker could do.

## What counts as a vulnerability

In scope:

- Money created, lost or moved twice: an unbalanced ledger, a double spend, a retry that moves money again.
- One user reading or moving another user's money or data.
- Bypassing authentication, PIN checks, rate limits or the two-operator approval of adjustments.
- A forged bank callback or webhook that is accepted.
- Secrets or personal data in logs, error messages or responses.

Known limits, not vulnerabilities:

- The admin port (health, metrics, log level) has no authentication. Do not expose it.
- The database passwords in `deploy/` are for local containers only.
- Hosting controls such as TLS termination, network policy and disk encryption belong to a deployment, which this repository does not include.

The threat model is in [docs/security-and-data-protection.md](docs/security-and-data-protection.md).
