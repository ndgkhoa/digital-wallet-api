# Security and data protection

What an attacker or a mistake could do to money and personal data, and what stops it. Each control has a test or a tool that proves it. Based on [STRIDE](https://learn.microsoft.com/en-us/azure/security/develop/threat-modeling-tool-threats), the [OWASP API Security Top 10](https://owasp.org/API-Security/) and Vietnam's [Law on Personal Data Protection 91/2025/QH15](https://thuvienphapluat.vn/van-ban/EN/Bo-may-hanh-chinh/Law-91-2025-QH15-Personal-Data-Protection/665440/tieng-anh.aspx) with [Decree 356/2025/ND-CP](https://thuvienphapluat.vn/van-ban/Quyen-dan-su/Nghi-dinh-356-2025-ND-CP-huong-dan-Luat-Bao-ve-du-lieu-ca-nhan-687428.aspx), both in force since 1 January 2026.

## Assets
Balances and the ledger; user accounts and sessions; personal data (phone, name, bank account numbers, IP addresses); signing keys and secrets; the audit trail.

## Threats and controls

| Threat | Control | Proved by |
|---|---|---|
| Account takeover by password guessing | 15-character passwords, common passwords refused, argon2id, rate limits per user and IP that fail closed, generic login errors | brute-force test |
| Stolen refresh token | rotation; reuse of an old token revokes the whole session family | reuse test |
| Stolen access token used for payments | 15-minute tokens; PIN required for every money movement | Bruno request without the PIN header |
| Reading or moving another user's money (BOLA) | the service checks the actor owns the resource; other users' IDs return 404 | cross-user test on every endpoint |
| Changing fields the client should not set | OpenAPI with `additionalProperties: false`; commands built field by field | schema test |
| Double spending by concurrent or repeated requests | row locks in ID order, balance check after the lock, idempotency keys | concurrency and retry-storm tests |
| Forged or replayed bank callback | HMAC over timestamp and body (staging and production refuse the local secret), 5-minute window, constant-time compare, dedupe by bank reference; the callback is treated as a hint and confirmed with a status query before money moves | callback tests |
| A service taking payments it should not | the gRPC API requires a client certificate from the payments CA (mTLS, TLS 1.3, as the OWASP gRPC cheat sheet advises); its URI SAN must name an active merchant; a merchant sees and changes only its own payments | `TestPaymentService_AuthenticatesTheCaller` |
| A merchant holding money the customer never agreed to | a merchant names no wallet; money is held only when the customer approves the payment with their PIN, in their own wallet, as PayPal orders and wallet QR checkouts do | `TestApprove_Refuses`, `TestApprove_TwoCustomersAtOnceOnlyOnePays` |
| Insider moving money | a reconciliation correction posts only when an operator other than the one who proposed it approves it (maker-checker, also a database check); every operator action audited in the same transaction; the app role cannot update or delete journal or audit rows | `TestApprove_Refuses`, `TestLog_AppCannotChangeARecord`, role test |
| SSRF through merchant webhook URLs | HTTPS only, no redirects, no proxy, and private, loopback, link-local, multicast and shared (100.64/10) addresses refused at connect time, after DNS resolution; `WALLET_WEBHOOK_ALLOW_PRIVATE_NETWORKS` opens them in local and test only | `TestSender_RefusesPrivateAddresses`, `TestSender_DoesNotFollowRedirects`, `TestCreateEndpoint_RefusesURLs` |
| Secret leaks | secrets only from the environment; redacting types and handler; gitleaks on staged files (lefthook), on a change's new commits (CI) and on all history (nightly); a known-safe finding is ignored only by its fingerprint in `.gitleaksignore` | log scan in e2e, gitleaks |
| Vulnerable or tampered dependencies | pinned versions, govulncheck, trivy, Dependabot, SBOM, cosign signature | CI gates |
| Denial of service | timeouts, body and header limits, max page size, rate limits | load tests |
| Tokens or personal data kept by a cache, or a response sniffed or framed by a browser | every response sends `Cache-Control: no-store`, `X-Content-Type-Options: nosniff`, `Content-Security-Policy: frame-ancestors 'none'` and `X-Frame-Options: DENY` (OWASP REST Security Cheat Sheet) | handler test |

## Authentication

- Passwords are 15 to 128 characters: a password alone signs the user in, and NIST SP 800-63B-4 asks for 15 then (8 only with a second factor); OWASP ASVS 5.0 (6.2.1) accepts 8 but strongly recommends 15. Registration refuses the 5,355 common passwords of that length in a breach corpus (Pwdb top million, SecLists), compared whole and ignoring case, as ASVS 6.2.4 and NIST ask, and says why. They are hashed with argon2id at the second recommended setting of RFC 9106: 64 MiB, 3 passes, 4 lanes, 16-byte salt. The PHC string stores the setting, so raising it later keeps old hashes valid. Hashes run at most `GOMAXPROCS / 4` at a time, so a burst of logins cannot exhaust memory.
- A login with an unknown phone number still verifies a decoy hash, so the response time does not reveal which numbers are registered. Both cases answer `invalid_credentials`.
- Access tokens are EdDSA JWTs valid for 15 minutes, with `iss`, `aud`, `sub` (user), `sid` (session), `role`, `iat`, `nbf`, `exp` and `jti`. The parser accepts only `EdDSA` and requires issuer, audience and expiry, as RFC 8725 advises.
- Signing keys come from `WALLET_AUTH_SIGNING_KEYS` as `key-ID:seed` pairs made by `wallet keygen`; `WALLET_AUTH_ACTIVE_KEY_ID` picks the one that signs. To rotate, add the new key, make it active, and remove the old one after 15 minutes. Staging and production refuse the all-zero local key.
- A session lasts 30 days from login. Each refresh returns a new refresh token and marks the old one used; presenting a used one revokes the session, and every other refresh token of it stops working. Refresh tokens are 256 random bits, stored as SHA-256 digests.
- Logout revokes the session, so its refresh token stops working. Its access token stays valid until it expires, at most 15 minutes; this is the price of not reading the database on every request.
- The transaction PIN is six digits; one repeated digit, runs such as 123456, and the 11,076 six-digit PINs among the UK NCSC's 100,000 most used passwords (keypad patterns such as 147258 among them) are refused. Setting it asks for the password again. It is stored as NIST SP 800-63B and OWASP advise for memorized secrets, PINs included: peppered with HMAC-SHA256 under a key from `WALLET_AUTH_PIN_KEYS` (made by `wallet keygen`, kept outside the database, rotated like the signing keys; the stored hash names its key), then hashed with argon2id at m=8 MiB, t=1, p=1. Six digits are only a million guesses, so the pepper and the lockout carry the protection; argon2id is defence in depth if the pepper leaks, at a cost light enough for every transfer (measured in `docs/benchmarks.md`). Staging and production refuse the all-zero local key. Each check compares and counts under the PIN row's lock, so parallel guesses cannot pass the limit and parallel right PINs never lock it; the fifth wrong PIN locks it for 15 minutes, and a right one resets the count. Three locks in a row, 15 wrong PINs, block it until its owner sets it again with the password (audited as `pin.blocked`), well inside the 100 consecutive failures NIST SP 800-63B allows; without that cap, five guesses every 15 minutes would try all million PINs in under six years (480 a day).
- Staff roles read through `/v1/admin`: `support`, `operator` and `admin` may read any ledger account and its postings, and the settlement breaks; only `operator` and `admin` may assign, resolve, approve or reject a break. Customers get 403. Staff users are created by `wallet seed` in local and test; production provisioning comes with the operator tooling. Only `operator` and `admin` may freeze a wallet or lift a freeze, with a reason that goes to a `wallet.frozen` or `wallet.unfrozen` audit record in the same transaction.
- Each operation in `api/openapi.yaml` declares its security and its allowed roles in `x-roles`. The request validator enforces both, so an operation cannot be added without them; a test walks the document and calls every secured operation without a valid token.

## Rate limits

Counted in Redis with the generic cell rate algorithm (`redis_rate`). Every response carries `RateLimit-Limit`, `RateLimit-Remaining` and `RateLimit-Reset`; a 429 adds `Retry-After`.

| Rule | Key | Limit | Redis down |
|---|---|---|---|
| `ip` | client IP | 600 a minute, every request except bank callbacks | let through, counted in `wallet_ratelimit_bypassed_total` |
| `bank-callback-ip` | client IP | 6,000 a minute, for `POST /v1/bank/callbacks` only: the bank sends from few addresses and the HMAC guards the route | let through |
| `register-ip` | client IP | 20 an hour | let through |
| `login-ip` | client IP | 20 a minute | 503 |
| `login-phone` | phone number | 5 in 15 minutes | 503 |
| `refresh-ip` | client IP | 60 a minute | 503 |
| `reauth-user` | user | 5 in 15 minutes, for setting the PIN and closing the account, which ask for the password | 503 |
| `transfer-user` | user | 30 a minute, for sending money | open: PIN guesses are capped in Postgres, and locks and limits there protect the money |
| `transfer-quote-user` | user | 30 a minute, for quoting a transfer, which shows the recipient's name | 503: a quote must not become a way to list names |
| `withdrawal-user` | user | 10 a minute, for withdrawals | open, for the same reason |
| `payment-approval-user` | user | 30 a minute, for approving merchant payments | open, for the same reason |

## Database roles

| Role | Used by | Rights |
|---|---|---|
| `wallet_owner` | `wallet migrate` (`WALLET_DB_MIGRATE_URL`) | owns the schema; runs DDL |
| `wallet_app` | `serve`, `worker` (`WALLET_DB_URL`) | `SELECT`, `INSERT` on journal and audit tables; `SELECT`, `INSERT`, `UPDATE` on the rest; `SELECT` only on views; `DELETE` only on River's job tables; no DDL. Idempotency keys are kept: `wallet verify` checks each against its transfer or withdrawal |
| `wallet_readonly` | reports, and `wallet verify` when `WALLET_DB_URL` names it | `SELECT` only |

Migrations grant rights explicitly. A test connects as `wallet_app` and checks that `UPDATE` and `DELETE` on postings and audit rows fail.

## Personal data

| Data | Purpose | Stored as | Kept |
|---|---|---|---|
| Phone number | login, finding a recipient | plain (it is the login), masked in logs | while the account is open, then pseudonymised |
| Full name | showing the recipient before a transfer (`POST /v1/transfers/quote`, rate limited) | plain | as above |
| Bank account number | withdrawals | AES-256-GCM in the app with a key ID, bound to the withdrawal's reference, plus last four digits and an HMAC for lookups | as above |
| Password | authentication | argon2id hash | until changed |
| Transaction PIN | confirming transfers | HMAC pepper, then argon2id | until changed; replaced on closure |
| Transfer note | message between sender and recipient | plain, max 140 characters | with the transfer |
| Payment description | what a merchant shows the customer about a hold | plain, at most 140 characters | with the payment |
| Deposit reference | matching a bank transfer to the wallet it is for | plain, one per wallet | with the wallet |
| Settlement file rows | proving our books match the bank's, and disputes | each row as the bank wrote it | 10 years, per the Law on Accounting |
| Webhook signing secret | lets a merchant check that an event came from us | AES-256-GCM under `WALLET_WEBHOOK_SECRET_KEYS`, bound to the endpoint; shown once when created | while the endpoint exists |
| Bank callbacks | what the bank reported, for disputes and reconciliation; a real bank's may name the sender and their account | the signed JSON as received | 10 years, per the Law on Accounting |
| IP address, user agent | security and audit | plain in audit rows | 1 year |
| Logs | operations | no personal data except masked values | 30 days |
| Transfers, transactions and journal | accounting and legal records: who paid whom, amounts, fees | plain, never deleted; parties are wallet IDs | 10 years, per the Law on Accounting |

- Records about money (transfers, the journal, deposits, withdrawals, bank account numbers, holds, bank callbacks, settlement rows) and audit records of sign-ins and actions are sensitive personal data under Article 4(1) of Decree 356/2025; [ADR 0010](adr/0010-treat-wallet-records-as-sensitive-personal-data.md) records the check and what a deployment must add. Repeat the check before every release and once a year.
- Consent at registration is stored with the policy version and time; there is no processing beyond the stated purposes.
- A user can export their data (`GET /v1/me/export`) and close their account. Closing needs the password, an empty wallet and nothing on its way: no withdrawal waiting for the bank and no payment still held, since either would bring money back to a closed wallet (a database trigger refuses it). It pseudonymises the profile, replaces the password and PIN hashes and revokes every session; the ledger keeps the IDs only. An access token issued before closing gets 401 on any call that reads the account.
- Staff have no view of a customer's personal data: the admin API shows ledger accounts and postings, settlement breaks and wallet statuses, which carry IDs and amounts. A support tool that shows personal data must mask it by default and audit every full value it reveals, with the reason.
- Encryption keys come from the environment with a `kid`, so they can be rotated; old keys stay readable until rows are re-encrypted.
- A breach of personal data follows the incident process in `docs/templates/incident-report.md`: sensitive data exposed or lost is notified to the authority and each affected user within 72 hours (Article 8(3) of Decree 356/2025).

## Not covered
Hosting controls (network, disk encryption, key management service, access to production) belong to a deployment, which is out of scope.
