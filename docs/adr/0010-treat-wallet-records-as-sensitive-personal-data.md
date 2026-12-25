# 0010. Treat wallet records as sensitive personal data

- Status: accepted
- Date: 2026-12-23

## Context
Decree 356/2025/ND-CP, in force since 1 January 2026 (Article 42), details the Law on Personal Data Protection. Before a release, the personal-data table in [security and data protection](../security-and-data-protection.md) is checked against it. Read from the official text (Official Gazette No. 18, 18 January 2026; quotes translated from Vietnamese):

- Article 4(1) lists sensitive personal data. Point k includes bank account login names and passwords, bank card data, a bank account's transaction history, and *"financial and credit information, and information on the activities and financial transaction history … of customers at … intermediary payment service providers"*. An e-wallet is an intermediary payment service. Point l covers data that tracks behaviour and use of online services.
- Article 4(2): sensitive data needs rules limiting who may access it, processing procedures and security measures.
- Article 8(1): in finance and banking, apply the national standards for protection and de-identification, assess compliance once a year, and log every processing activity on personal data.
- Article 8(3): within 72 hours of finding that sensitive data in finance or banking was exposed or lost, notify the specialised protection authority and the data subjects, with at least the content of Article 28(1).
- Article 41: the five-year relief for small businesses and start-ups does not apply to one that processes sensitive personal data directly.

## Options
| Option | For | Against |
|---|---|---|
| Treat only bank account numbers and secrets as sensitive | Fewer controls | Point k names transaction history at a payment intermediary; the wallet's core records would be misclassified |
| Treat every wallet record about money, and behaviour logs, as sensitive | Matches points k and l as written; the controls mostly exist | More to log, assess and report |

## Decision
Sensitive under Article 4(1)(k): transfers, the journal and statements, deposits, withdrawals and bank account numbers, holds and payments, bank callbacks and settlement file rows. Sensitive under point l: audit records of sign-ins and actions with IP address and user agent. Phone number, name and deposit reference are personal data, not sensitive; passwords and PINs are kept only as hashes.

## Consequences
In place:
- Access is limited by role per operation; the app's database role cannot change the journal or audit rows; support sees masked values ([security and data protection](../security-and-data-protection.md)).
- Bank account numbers and webhook secrets are encrypted with AES-256-GCM under rotatable keys; logs carry no personal data except masked values.
- A breach follows the incident process; the incident template is updated to name the 72-hour notice to the authority and to each affected user.

Not yet, and required before the wallet holds real customers' data (deployment is out of this project's scope):
- A record of every processing activity on personal data (Article 8(1)). Today sign-ins, PIN changes, closures and operator actions are audited, but reads of statements and exports are not.
- A yearly compliance assessment against the decree, recorded here as a new ADR.
- Applying the national technical standards for protection and de-identification once chosen for the deployment.
- The consent text itself: the service stores which policy version a user accepted, while the policy, which must state purposes, sources, retention and how to withdraw (Article 8(2)), belongs to the product.
