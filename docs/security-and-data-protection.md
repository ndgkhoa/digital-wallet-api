# Security and data protection

What an attacker or a mistake could do to money and personal data, and what stops it. Each control has a test or a tool that proves it. Based on [STRIDE](https://learn.microsoft.com/en-us/azure/security/develop/threat-modeling-tool-threats), the [OWASP API Security Top 10](https://owasp.org/API-Security/) and Vietnam's [Law on Personal Data Protection 91/2025/QH15](https://thuvienphapluat.vn/van-ban/EN/Bo-may-hanh-chinh/Law-91-2025-QH15-Personal-Data-Protection/665440/tieng-anh.aspx) with [Decree 356/2025/NĐ-CP](https://thuvienphapluat.vn/van-ban/Quyen-dan-su/Nghi-dinh-356-2025-ND-CP-huong-dan-Luat-Bao-ve-du-lieu-ca-nhan-687428.aspx), both in force since 1 January 2026.

## Assets
Balances and the ledger; user accounts and sessions; personal data (phone, name, bank account numbers, IP addresses); signing keys and secrets; the audit trail.

## Threats and controls

| Threat | Control | Proved by |
|---|---|---|
| Account takeover by password guessing | argon2id, rate limits per user and IP that fail closed, generic login errors | brute-force test |
| Stolen refresh token | rotation; reuse of an old token revokes the whole session family | reuse test |
| Stolen access token used for payments | 15-minute tokens; PIN required for every money movement | e2e test without PIN |
| Reading or moving another user's money (BOLA) | the service checks the actor owns the resource; other users' IDs return 404 | cross-user test on every endpoint |
| Changing fields the client should not set | OpenAPI with `additionalProperties: false`; commands built field by field | schema test |
| Double spending by concurrent or repeated requests | row locks in ID order, balance check after the lock, idempotency keys | concurrency and retry-storm tests |
| Forged or replayed bank callback | HMAC over timestamp and body, 5-minute window, constant-time compare, dedupe by bank reference; the callback is treated as a hint and confirmed with a status query before money moves | callback tests |
| Insider moving money | adjustments need a second operator (maker-checker); every operator action audited in the same transaction; the app role cannot update or delete journal or audit rows | role test, audit test |
| SSRF through merchant webhook URLs | HTTPS only, no redirects, private and link-local addresses refused after DNS resolution | webhook URL tests |
| Secret leaks | secrets only from the environment; redacting types and handler; gitleaks in CI and lefthook | log scan in e2e, gitleaks |
| Vulnerable or tampered dependencies | pinned versions, govulncheck, trivy, Dependabot, SBOM, cosign signature | CI gates |
| Denial of service | timeouts, body and header limits, max page size, rate limits | load tests |

## Database roles

| Role | Used by | Rights |
|---|---|---|
| `wallet_owner` | `wallet migrate` (`WALLET_DB_MIGRATE_URL`) | owns the schema; runs DDL |
| `wallet_app` | `serve`, `worker` (`WALLET_DB_URL`) | `SELECT`, `INSERT` on journal and audit tables; `SELECT`, `INSERT`, `UPDATE` on the rest; no `DELETE` except idempotency and job cleanup; no DDL |
| `wallet_readonly` | reports, `admin verify` | `SELECT` only |

Migrations grant rights explicitly. A test connects as `wallet_app` and checks that `UPDATE` and `DELETE` on postings and audit rows fail.

## Personal data

| Data | Purpose | Stored as | Kept |
|---|---|---|---|
| Phone number | login, finding a recipient | plain (it is the login), masked in logs | while the account is open, then pseudonymised |
| Full name | showing the recipient before a transfer | plain | as above |
| Bank account number | withdrawals | AES-256-GCM encrypted in the app, plus last four digits and an HMAC for lookups | as above |
| Password, PIN | authentication | argon2id hash | until changed |
| IP address, user agent | security and audit | plain in audit rows | 1 year |
| Logs | operations | no personal data except masked values | 30 days |
| Transactions and journal | accounting and legal records | plain, never deleted | 10 years, per the Law on Accounting |

- Financial data is treated as sensitive personal data. Before a release, check this against the list in Decree 356/2025 and record the result in an ADR.
- Consent at registration is stored with the policy version and time; there is no processing beyond the stated purposes.
- A user can export their data (`GET /v1/me/export`) and close their account. Closing pseudonymises the profile; the ledger keeps the IDs only.
- Support staff see masked values. Revealing a full value needs a reason and writes an audit record.
- Encryption keys come from the environment with a `kid`, so they can be rotated; old keys stay readable until rows are re-encrypted.
- A breach of personal data follows the incident process in `docs/templates/incident-report.md`, including notifying the authority within the period the law sets.

## Not covered
Hosting controls (network, disk encryption, key management service, access to production) belong to a deployment, which is out of scope.
