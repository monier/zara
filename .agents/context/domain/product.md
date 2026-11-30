# Context: Product — Zara

## What it does

A signed-in user creates a short-lived **vault**, puts rich-text items and files in it (any number,
any order), and shares it through a short link (`/v#<ID>`) plus a 6-character password. A
**viewer** needs no account: with the link and the password they see the content live and can
read and download, never change it. Everything is encrypted in the browser; the server stores and
relays ciphertext only.

## Users and roles

| Role | Permissions | Can |
|---|---|---|
| `SuperAdmin` | `Global-ReadWrite` | Everything, including administration (users, settings, jobs). Still cannot read anyone's vault |
| `Standard` | `Vault-Read`, `Vault-Write` | Own vaults only |
| Viewer | none (no account) | Read and download one vault, with its link and password |

The first account registered on an instance — by password or by single sign-on — becomes
`SuperAdmin`; later registrations wait for approval unless automatic approval is on. Single sign-on
(OpenID Connect providers configured in Settings) identifies an account by provider and subject;
such an account also sets an encryption passphrase, because the identity provider cannot hold its
keys.

## Key numbers

- Vault ID: 8 characters `A–Z a–z 0–9` plus 1 to 3 hyphens at random positions (63 layouts), all
  significant; travels in the URL fragment, never sent
  to the server. Share password: 6 characters `A–Z 0–9`.
- Expiry: 5 h by default, changeable, never more than 7 days after creation; at expiry all
  ciphertext is deleted.
- Failed password attempts: 3 per viewer per rolling 24 h with 30 s between attempts; the owner is
  warned above 10; 20 on one password rotates it automatically.

## Where the specification lives

The full plan (constraints, cryptography, data model, API, access rules, live updates, screens,
jobs, statelessness, security gates) and the clickable mockups are developer inputs kept out of
git, in `temp/zara-platform/` (`plan.md`, `mockups/index.html`). The work is delivered as ten drafts
run in order by the ai-assist `execute-drafts` skill; their working folders live under the
git-ignored `plans/`.
