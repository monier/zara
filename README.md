# zara

Short-lived encrypted vaults for text and files, shared through a short link and a 6-character
password. A signed-in owner puts rich text and files in a vault; a viewer needs no account, sees
changes live, and can only read and download. Everything is encrypted in the browser — the server
stores and relays ciphertext only, and keeps nothing that matters in process memory, so any number
of instances can serve it and survive restarts.

> **Status:** feature-complete for its first version (ten foundation drafts): accounts with
> approval and roles, administration (users, settings, jobs), vaults with live rich text, sharing
> with the attempt rules, files up to 2 GiB, retention jobs, OpenID Connect single sign-on, and the
> statelessness, hardening and documentation pass. See "Known limits" before deploying.

---

## Run it from a clean clone

**Prerequisites** — `git`, GNU `make`, **Podman** (or Docker) with Compose v2, **Go 1.26** (the
modules pin 1.26.11; an older 1.26 downloads that toolchain by itself), **Node.js 24 LTS** with npm,
and network access for the first install and image builds. PostgreSQL and every other service run
in containers; nothing else is installed on the machine. On macOS, start the Podman machine first
(`podman machine start`).

```bash
git clone <repository-url> zara && cd zara
make init-env   # creates .env from .env.example and generates a random APP_SECRET
make install    # Go modules and npm packages of every app
make start      # builds the web app, stages it into the API image, starts the stack
```

Open **http://localhost:5600**, choose **Register**, and create the first account: on an empty
instance it becomes the **SuperAdmin** and is active at once. `make shutdown` stops the stack;
`make teardown` also removes its data.

| URL | What |
|---|---|
| http://localhost:5600 | Zara — the API serves the web app; the API itself is under `/api/v1` |
| http://localhost:5601 | OIDC simulator (dev only) — add it in Settings → Single sign-on with issuer `http://oidc-simulator:8080`, client id `zara-dev`, client secret `dev-simulator-client-secret` |
| http://localhost:2600 | Adminer (database UI, auto-login) |
| http://localhost:2601 | Allure dashboard (latest e2e run and trend) |

For frontend work with hot reload, keep the stack running and run `npm run dev` in `apps/web`
(http://localhost:3600, `/api` proxied to 5600). Ports use this repository's digit 6 (`AGENTS.md`).

---

## What it does

- **Vaults.** "New vault" creates, in one click and entirely in the browser, a vault with an
  ID of 8 letters and digits (`A–Z a–z 0–9`) with 1 to 3 hyphens at random positions, and a 6-character password (`A–Z 0–9`). A vault
  holds any number of rich-text blocks (saved 400 ms after the last keystroke) and files (up to
  2 GiB each, encrypted in 4 MiB chunks, three uploading at once, resumable after a reload, a browser
  restart or a server restart).
- **Sharing.** The link is `https://<host>/v#<ID>`, e.g. `/v#Ab-3x9K-qT`. A viewer opens it (or types the
  ID at `/v`, exactly as shown: capitals and hyphens are part of it),
  enters the password, and sees the vault live: text edits and new files appear without reloading,
  files download with every chunk verified. The viewer can never change anything.
- **Password rules.** Only failed attempts count: 3 per viewer per rolling 24 h, 30 s after each
  failure. Above 10 failures in total the owner is warned; 20 failures on one password rotate it
  automatically (completed by the owner's browser, at once or at their next visit — the server
  never knows a password). The owner can rotate at any time with one click.
- **Expiry and retention.** A vault lives 5 hours by default; its expiry can be changed at any time
  but never past 7 days after creation. At expiry all its ciphertext is deleted by the vault's own
  job, with an hourly sweep as a safety net. Accounts not signed in for 90 days (configurable) are
  deleted with their vaults — never a SuperAdmin.

### Roles and registration

| Role | Can |
|---|---|
| `SuperAdmin` (`Global-ReadWrite`) | Everything, including Users, Settings and Jobs — and still cannot read anyone's vault |
| `Standard` (`Vault-Read`, `Vault-Write`) | Their own vaults only |
| Viewer (no account) | Read and download one vault, with its link and password |

Anyone can register (5 registrations per address per hour). The first account becomes SuperAdmin;
later ones wait for a SuperAdmin's approval ("Waiting for approval") unless automatic approval is
on in Settings. A SuperAdmin can add accounts (a temporary password is shown once and must be
changed at first sign-in), change roles, disable, reset passwords (which deletes that user's vaults:
they can no longer be opened) and delete accounts; the last active SuperAdmin cannot be removed.
There is no email: no verification and **no password recovery** — a forgotten password means the
account's vaults are lost.

**Single sign-on** (OpenID Connect, authorisation code with PKCE): providers are managed in Settings
and get a button on the sign-in screen. An SSO account is identified by provider and subject, never
by email, and also sets an **encryption passphrase** at its first sign-in — the identity provider
authenticates the person but cannot hold their keys.

---

## The zero-knowledge model and its limits

All cryptography runs in the browser (`apps/web/src/services/crypto/`): Argon2id (64 MiB, 3 passes)
for the two low-entropy secrets — the account password or passphrase, and the vault ID — and
WebCrypto AES-256-GCM, HKDF-SHA-256 and HMAC-SHA-256 for everything else.

- **Accounts.** The password (or SSO passphrase) has at least 8 characters, checked in the browser
  only, because it never leaves it. It derives an auth key —
  the server stores only its own Argon2id of it — and a key-encryption key that wraps a random
  account key. That account key is kept in the browser as a non-extractable key until sign-out, so
  vaults reopen after a reload or a browser restart without typing the password again; on another
  device, signing in unwraps it from the server-held copy.
- **Vaults.** Each vault has a random key, stored only wrapped (under the account key for the owner,
  under a key derived from the link and the password for viewers). Text, file manifests (name,
  type, size, the file key, a whole-file digest) and file chunks are sealed under it.
- **The short link.** The vault ID travels only in the URL fragment, which browsers never send. The
  browser derives from it, with Argon2id and an instance-wide public salt, a **tag** (the only thing
  the server receives, to find the vault) and a link secret (never sent). With the password it
  derives the verifier that unlocks the share copy of the vault key. The server holds neither the
  vault ID nor the password.

**What the server can see:** ciphertext, sizes and chunk counts, timestamps, attempt counters, the
tag, the hash of the share verifier, and — like any web server — the viewer's IP address (stored and
logged only as a keyed hash). A SuperAdmin sees the same and cannot decrypt anything.

**Known limits, stated plainly:**

- **The link's strength is that of its short ID.** Reading a vault from a stolen database means
  finding the vault ID behind its tag: 62⁸ × 63 hyphen layouts ≈ 1.4 × 10¹⁶ candidates, each costing one memory-hard
  Argon2id run (64 MiB) — on the order of tens of millions of CPU-years on ordinary hardware, less with
  specialised hardware. Once the ID is found, the 6-character password adds almost nothing. This is
  far weaker than a 256-bit key, and far beyond what a vault that lives at most 7 days justifies
  attacking; it is the price of a link short enough to type. Online guessing is bounded separately:
  a guess cannot even be formed without the ID, and no password ever sees more than 20 failures.
- **Rotation re-wraps, it does not re-encrypt.** A new password revokes every viewer session, but a
  viewer who already unlocked the vault keeps what they downloaded and, in principle, the old
  vault key.
- **A web app receives its code from the server.** A malicious or compromised server could ship
  altered code that leaks keys. The mitigations are a strict Content-Security-Policy (no inline
  script or style, no other origin), no third-party request of any kind, and hashed asset names —
  not a guarantee.
- **Metadata is visible**: sizes, counts, timing and the viewer's IP address.
- **No recovery**: a forgotten password or passphrase cannot be reset without losing that account's
  vaults (a SuperAdmin reset creates new keys and deletes the old vaults).

---

## Running in production

- **One container image** (`apps/api/Dockerfile.with-frontend`) serves the API and the web app on
  one origin, plus **PostgreSQL** and **one private bucket of any S3-compatible service** for file
  chunks, shared by every instance (tested with Versity S3 Gateway; AWS S3 and other services that
  speak the S3 API work the same). Put it behind HTTPS (the cookies are `Secure`; HSTS is sent).
- **Chunk storage**: create the bucket yourself (the API never creates it) and keep it private
  (block public access). Give the API an access key limited to `s3:PutObject`, `s3:GetObject`,
  `s3:DeleteObject` and `s3:ListBucket` on that bucket (and prefix). The endpoint must be `https`.
  Optionally add a lifecycle rule expiring `staging/` after 2 days. Content is encrypted in the
  browser, so server-side encryption is optional. If the storage is down, uploads and downloads
  answer `503` (the browser retries) and `/api/v1/ready` reports not ready; vaults and text keep
  working.
- **Several instances**: run as many as you like with the same environment. Sessions, rate limits,
  attempt counters, settings, single sign-on handshakes, jobs and live-update sequence numbers live
  in PostgreSQL; live updates fan out through `LISTEN/NOTIFY`; migrations take an advisory lock, so
  instances may start together. A reverse proxy in front must: accept request bodies of 4 MiB + 16
  bytes, not buffer `text/event-stream` responses, pass the client address in a header you name in
  `TRUSTED_PROXY_HEADER` (and list its networks in `TRUSTED_PROXY_CIDRS`), and either not log query
  strings or log them to the same standard (the app logs none).
- **Secrets** come from the environment only. `APP_SECRET` signs cookies and seals the SSO client
  secrets and handshakes; the API refuses to start without it and never generates one. Every
  instance needs the same value; changing it signs everyone out and makes stored SSO client secrets
  unreadable (re-enter them in Settings).

### Configuration reference

| Variable | Required | Default | Meaning |
|---|---|---|---|
| `APP_SECRET` | yes | — | ≥ 32 characters (base64 of 32 random bytes). Cookie signing, keyed hashes, sealing of SSO secrets |
| `DATABASE_URL` | yes | — | PostgreSQL URL |
| `DB_SCHEMA` | no | `zara` | Schema holding every table (River's included) |
| `PORT` | no | `8080` | Listen port inside the container |
| `WEB_DIR` | no | `/app/web` | Folder of the built web app |
| `S3_ENDPOINT` | yes | — | Base URL of the S3-compatible service holding file chunks (`https://…`) |
| `S3_REGION` | yes | — | Signing region (`us-east-1` for most self-hosted services) |
| `S3_BUCKET` | yes | — | The existing private bucket |
| `S3_PREFIX` | no | empty | Key prefix ending in `/`, so several instances with their own schema can share a bucket; one prefix per schema |
| `S3_ACCESS_KEY_ID` / `S3_SECRET_ACCESS_KEY` | yes | — | The bucket's credentials (never logged) |
| `S3_FORCE_PATH_STYLE` | no | `false` | `true` for most self-hosted services (bucket in the path, not the host name) |
| `LOG_LEVEL` | no | `info` | `verbose`, `debug`, `info`, `warning`, `error` (JSON logs on stdout) |
| `TRUSTED_PROXY_HEADER` | no | empty | Header carrying the client address set by your reverse proxy (e.g. `X-Forwarded-For`) |
| `TRUSTED_PROXY_CIDRS` | with the header | empty | Comma-separated networks of the proxies allowed to set it |
| `PUBLIC_URL` | for single sign-on | empty | The instance's own origin (e.g. `https://zara.example`); the redirect URI is `<PUBLIC_URL>/api/v1/auth/oidc/callback`. Empty: single sign-on is off |

`ZARA_DEV_OIDC_HTTP`, `ZARA_DEV_S3_HTTP` and `ZARA_E2E_TEST_CLOCK` exist for the local and e2e
stacks only (an http identity provider, the http local storage gateway, a movable share clock); `make lint` fails if an image or the environment
template sets them. The local stack's variables (`POSTGRES_*`, host ports, e2e artifacts) are in
`.env.example`.

### Settings (in the app, SuperAdmin only)

Automatic approval (off); limits — text block 4 MiB, file 2 GiB, vault 10 GiB, 100 items per vault;
default vault lifetime 5 h and maximum 168 h (7 days, also a hard ceiling in code); account
retention 90 days. Limits apply to new content only.

---

## Development

### Repository layout

| Path | Description |
|---|---|
| `apps/api/` | Go backend — the HTTP API under `/api/v1`, server-sent events, retention jobs, and the host of the built web app |
| `apps/web/` | React + TypeScript + Vite + Tailwind single-page app — owner app (`/`), viewer app (`/v`), administration, all cryptography |
| `apps/oidc-simulator/` | **Development and e2e only, never deployed** — a stand-in OpenID Connect provider |
| `e2e/` | Containerised Playwright suite (`make e2e-run`) |
| `tools/` | Adminer and the Allure dashboard (dev stack only) |
| `infra/local/` | Compose stacks (dev and ephemeral e2e), the e2e proxy and host control script, `generate-secrets.sh` |
| `docs/` | `architecture.md`, `database.md` |
| `.agents/` | AI context for this repository |

Architecture, data flow and the database are described in `docs/architecture.md` and
`docs/database.md`; rules for contributors and AI tools in `AGENTS.md`.

### Make targets

| Target | Description |
|---|---|
| `init-env` | Create or sync `.env` from `.env.example`; generate empty local secrets |
| `install` | Install all dependencies |
| `build` | Build all apps, tools, and the e2e app |
| `start` / `update` | Stage the web app, pull registry images, (re)build and (re)create the containers, print the URLs |
| `shutdown` | Stop the stack |
| `prune` | Remove the stack's containers, locally built images and networks (volumes kept) |
| `teardown` | Remove everything the stack created, volumes included |
| `urls` | Print where the running apps are reachable |
| `test` | Run all unit tests (Go tests use a real PostgreSQL through testcontainers) |
| `lint` | Guards, security scans, `go vet`/`gofmt`, ESLint, Prettier |
| `scan` | Security scans: Semgrep (code) and osv-scanner (dependencies) — host binaries, else pinned images |
| `format` | Format all sources |
| `check` | Full quality gate: clean → install → format → lint (with the scans) → build → test |
| `db-migrate` / `db-reset` | Apply pending migrations / reset the schema to the committed migrations |
| `e2e-run` | Run the whole e2e suite in an ephemeral instance (see below); artifacts in a timestamped run folder |
| `e2e-clean` | Reset e2e execution results |

### End-to-end tests

`make e2e-run` builds and starts an isolated Compose project (`zara-e2e`, no network route out),
with a second API instance on the same database, two empty instances, the OIDC simulator and a
round-robin proxy over the two main instances, then runs the Playwright suite in its own container.
While it runs, `infra/local/e2e-control.sh` waits on the host for requests the suite writes into its
run folder, so the Resilience scenarios can really restart the API containers and read their logs —
no container engine socket is ever given to a container. Every browser context is watched for
Content-Security-Policy violations and requests to another origin. On exit everything is disposed
of and the command returns the suite's exit code; screenshots, videos, API logs, container logs and
the reports are in `e2e/artifacts/<run id>/`.

### Security scanning

`make scan` (part of `make lint` and `make check`) runs Semgrep over the sources and osv-scanner over
the four lockfiles. A confirmed false positive is suppressed on its own line with
`nosemgrep: <rule> -- <reason>`; an accepted advisory goes in `osv-scanner.toml` with its reason.

---

## Third-party licence exceptions

Licence audit of draft 10 (runner `standards/oss-licenses.md`): the API's production binary links 30
modules — 17 MIT, 5 BSD-3-Clause, 2 Apache-2.0 and 5 MPL-2.0 (River), read from each module's
`LICENSE` in the module cache because the `go-licenses` reporter could not be run; the OIDC simulator
uses the standard library only; the web app ships 58 npm packages, all MIT. Everything else below
is a build or test tool that is never shipped. Dependencies outside the approved list:

| Dependency | Version | Licence | Used by | Why this library | Obligation & how it is met | Approved by | Date |
|---|---|---|---|---|---|---|---|
| `github.com/riverqueue/river` (+ `riverdriver`, `riverpgxv5`, `rivershared`, `rivertype`) | v0.51.x | MPL-2.0 | `apps/api` (shipped, statically linked) | The job library named by the plan (§1.1) and the runner's `stacks/go.md`: durable PostgreSQL jobs with leader election and unique insertion; no approved-licence Go library offers both on PostgreSQL | File-level copyleft only: used unmodified, so nothing to publish; its source is available upstream. A patched fork would have to publish the patched files | pending developer confirmation | 2026-11-30 |
| `lightningcss` (+ its platform binaries) | 1.x | MPL-2.0 | `apps/web` build only (through Tailwind CSS 4) | Tailwind CSS 4's own CSS engine; not replaceable without leaving Tailwind (root `AGENTS.md` rule 5) | Build tool, unmodified, never shipped | pending developer confirmation | 2026-11-30 |
| `axe-core`, `@axe-core/playwright` | 4.x | MPL-2.0 | `e2e` only | The accessibility engine of the e2e suite (runner `stacks/e2e.md`); no approved-licence equivalent | Test tool, unmodified, never shipped | pending developer confirmation | 2026-11-30 |
| `minimatch`, `lru-cache`, `graceful-fs`, `@isaacs/nonrecursive-glob-match` | transitive | BlueOak-1.0.0 | `apps/web` dev tooling (ESLint, Vitest) | Transitive dependencies of the toolchain; BlueOak-1.0.0 is a permissive licence not on the runner's list | Dev tools, never shipped; permissive terms, notice kept in `node_modules` | pending developer confirmation | 2026-11-30 |

`caniuse-lite` (CC-BY-4.0, a data package used by the build only) is on the approved list.

---

## Contributing

- Read `AGENTS.md` first.
- Keep `docs/database.md` and `docs/architecture.md` up to date with any model or app changes.
- Run `make check` and `make e2e-run` before pushing.
