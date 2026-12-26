# SignalOps

SignalOps is an open-source, autonomous software reliability agent that connects your codebase, observability platforms, product analytics, and issue trackers.

It continuously monitors application health and product behaviour, investigates anomalies using source code and telemetry, attempts to reproduce bugs, and raises actionable engineering issues with supporting evidence.

With persistent memory, SignalOps develops an evolving understanding of your product, architecture, business logic, and historical incidents, enabling increasingly context-aware investigations.

Built to be self-hostable, extensible, and vendor-neutral, SignalOps works alongside your existing engineering tools rather than replacing them.

**Observe. Understand. Investigate. Reproduce. Learn.**

> Currently under active development.

## Stack

Go 1.27 / Chi / pgx, PostgreSQL, golang-migrate, React 19, Effect 4,
TypeScript 7, Vite, Tailwind CSS 4, pnpm, Oxlint, and Oxfmt.

```text
apps/api/cmd/server     HTTP API
apps/api/cmd/migrate    Embedded golang-migrate runner
apps/api/internal      API implementation and tests
apps/api/migrations    Versioned up/down SQL
apps/web               React application and Nginx proxy
```

## Self-host with Docker

Install the current Docker Engine (or Docker Desktop) with Compose v2. No local
Go, Node, or pnpm installation is required for the containerized stack.

1. Copy `.env.example` to `.env`.
2. Run `openssl rand -hex 32` and put its output in `POSTGRES_PASSWORD` in `.env`.
   Use a URL-safe password because Compose includes it in the connection URL.
3. Run:

```sh
docker compose up --build -d --wait
```

Open http://localhost:8080. Startup waits for PostgreSQL, applies migrations in a
one-shot container, starts the API, and then starts Nginx. Only Nginx is published;
PostgreSQL and the API stay on the private Docker network. API and web containers
run as non-root with read-only filesystems and dropped capabilities.

```sh
docker compose ps
docker compose logs -f api migrate web
docker compose down
```

`down` preserves the database volume. Do not use `down -v` unless you intend to
destroy the database. Back up PostgreSQL before deployments and schema changes.

The default bind address is localhost. For remote hosting, place a TLS reverse
proxy in front of port 8080 and configure `HOST_IP` appropriately. This is a
foundation with optional GitHub App authentication. Configure authentication below
before adding sensitive endpoints; every such endpoint must enforce server-side
session and resource authorization. The health/status endpoints remain public.

Dockerfiles use current official Alpine image tags, and Compose pulls current
base images on builds. This intentionally follows the latest image releases;
review PostgreSQL major-version changes and perform a supported database upgrade
before pulling a new major against an existing volume. The volume mounts at
`/var/lib/postgresql`, matching the PostgreSQL 18+ image layout.

## Local development

Requires Go 1.27+, Node 26+, and pnpm 12.30.1. Configure `.env` as above, then:

```sh
pnpm install --frozen-lockfile
docker compose -f compose.yaml -f compose.dev.yaml up -d --wait db
```

Set `DATABASE_URL` in the API/migration terminal, substituting your password:

```sh
export DATABASE_URL='postgres://signalops:YOUR_PASSWORD@127.0.0.1:5432/signalops?sslmode=disable'
pnpm db:up
pnpm dev:api
```

In another terminal run `pnpm dev`, then open http://localhost:5173. Vite proxies
`/api` to the Go server on port 8080. The Go commands read process environment
variables; they do not load `.env` automatically. Compose reads `.env` itself.

## Migrations

Create sequential pairs such as `000003_add_projects.up.sql` and
`000003_add_projects.down.sql` in `apps/api/migrations`. SQL is embedded at build
time, so rebuild containers after adding a migration.

```sh
pnpm db:up
```

To explicitly roll back **one migration** (potentially destructive):

```sh
pnpm db:down
```

For a running Docker deployment, apply migrations with
`docker compose run --rm migrate up`. An explicitly requested one-step rollback
uses `docker compose run --rm migrate down`. Never roll back without reviewing
the down SQL and taking a backup. Failed migrations can leave a dirty version;
inspect and repair the schema before using golang-migrate's administrative tools.

## Verification

```sh
pnpm check
```

This runs Oxfmt checks, Oxlint, go vet, TypeScript checks, Go race tests,
frontend API/schema tests, and production builds. Individual commands: `pnpm format`, `pnpm lint`,
`pnpm typecheck`, `pnpm test`, and `pnpm build`.

- `GET /healthz`: API process liveness (internal port 8080).
- `GET /readyz`: database/schema readiness (internal port 8080).
- `GET /api/status`: live API/database status, available through the web proxy.
- Web proxy `/healthz` checks Nginx only; it is not the API readiness endpoint.

The UI validates API responses using Effect Schema, manages shared state with
Effect Atom, and displays live connection and authentication state. GitHub login,
installation discovery, and per-user repository selection are implemented;
telemetry ingestion and background investigations are not implemented yet.

## GitHub authentication and repository selection

Register a **GitHub App**, not an OAuth App. The app's user authorization flow
provides login and limits repository access to the intersection of the user's
access and the app installation's repository access. No broad `repo` scope is
requested. Automated installation-token workers are not implemented yet.

### GitHub App settings

- Callback URL: `http://localhost:8080/api/auth/github/callback` locally, or
  your HTTPS `APP_BASE_URL` plus `/api/auth/github/callback` in production.
- Setup URL: your `APP_BASE_URL` plus `/`. Installations are discovered from
  GitHub after returning; callback query parameters never grant installation access.
- Leave "Request user authorization during installation" disabled. Users sign
  in first, then install/configure the app from their workspace.
- Keep expiring user access tokens enabled.
- Repository permissions: **Metadata: read-only** is sufficient for this selector.
  Request additional permissions only when implementing features that need them.
- Enable webhooks and set the webhook URL to your public HTTPS `APP_BASE_URL`
  plus `/api/auth/github/webhook`. Local webhook tests require a secure tunnel.
- Configure the same random webhook secret in GitHub and the API. The handlers
  process `github_app_authorization`, `installation`, and
  `installation_repositories` events, including authorization revocation,
  installation deletion/suspension, and removed repositories.

Set these in `.env` for Compose (never prefix secrets with `VITE_`):

```dotenv
APP_BASE_URL=http://localhost:8080
GITHUB_CLIENT_ID=your-github-app-client-id
GITHUB_CLIENT_SECRET=your-github-app-client-secret
GITHUB_APP_SLUG=your-github-app-slug
GITHUB_WEBHOOK_SECRET=your-random-webhook-secret
AUTH_ENCRYPTION_KEY=your-64-hex-character-encryption-key
AUTH_REGISTRATION_MODE=allowlist
AUTH_ALLOWED_GITHUB_IDS=12345678
AUTH_SESSION_IDLE_TTL=24h
AUTH_SESSION_ABSOLUTE_TTL=168h
```

Generate the encryption key and webhook secret independently with
`openssl rand -hex 32`. Keep the encryption key stable across replicas/restarts
and back it up separately from the database. Changing it requires users to sign
in again; previously encrypted credentials cannot be recovered without the old key.
Use secret injection or a secret manager for production and restrict `.env` access.
No application private key is required for these user-to-server flows.

The allowlist contains **numeric GitHub user IDs**, not usernames. Empty allowlists
admit nobody. Explicitly choose `AUTH_REGISTRATION_MODE=open` only if public
registration is intended. There is no automatic first-user administrator.
All auth settings may be left empty to run the public foundation with login
unavailable; partially configured authentication causes startup to fail.

Rebuild after configuration changes:

```sh
docker compose up --build -d --wait
```

For Vite development, export the auth variables in the API process environment,
set `APP_BASE_URL=http://localhost:5173`, and register the matching callback in
GitHub. Do not mix `localhost` and `127.0.0.1`; browser Origin checks are exact.
The Go process does not automatically read `.env`.

### Browser flow

1. "Continue with GitHub" starts a browser-bound, single-use, ten-minute PKCE flow.
2. Go exchanges the authorization code, checks admission, and saves the stable
   GitHub identity plus encrypted access/refresh tokens in one transaction.
3. The browser receives a new opaque HttpOnly session cookie. Only its hash is
   stored in PostgreSQL. Production HTTPS cookies use the `__Host-` prefix,
   `Secure`, `SameSite=Lax`, and no Domain attribute.
4. React loads `/api/auth/me`; the user and session-bound CSRF token stay in
   memory. Mutations require both an exact Origin and `X-CSRF-Token`.
5. Install/configure the GitHub App in a new tab, choose **Only select
   repositories**, then return and refresh connections.
6. Select an installation and repositories. Every save revalidates access with
   GitHub and persists server-provided IDs/names, never client-provided metadata.
7. Session security supports revoking individual browsers and signing out all
   browsers. This revokes SignalOps sessions, not the GitHub App authorization.

Repository selections are preferences, not durable authorization grants. Future
workers must revalidate access before using them. The selector only displays
currently accessible repositories. Webhooks remove selections when GitHub removes
installation access. Removing a user's direct GitHub permissions may leave a
stored preference, but it cannot bypass live access checks.

### API and security operations

- Public: `GET /api/auth/config`, `GET /api/auth/github/start`,
  `GET /api/auth/github/callback`, signed `POST /api/auth/github/webhook`.
- Session: `GET /api/auth/me`, `GET /api/auth/sessions`.
- CSRF-protected: `POST /api/auth/logout`, `POST /api/auth/logout-all`,
  `DELETE /api/auth/sessions/{id}`.
- GitHub: `GET /api/auth/github/install`, `GET /api/auth/github/installations`,
  `GET /api/auth/github/repositories?installation_id=...`.
- CSRF-protected selection: `PUT /api/auth/github/repositories/{id}` with
  `{"installation_id":42}`; `DELETE` the same path to deselect.

`401` means no valid SignalOps session. `403` means admission/CSRF/resource access
was denied. `409` with `github_reauthorization_required` means sign in again to
reconnect GitHub. Provider/database outages are errors, not anonymous sessions.
OAuth tokens are refreshed under a database row lock and rotated credentials are
persisted before reuse. Signed webhook deliveries are deduplicated. Keep webhook
delivery healthy so GitHub authorization revocations promptly revoke local sessions.

Auth routes are rate limited per client address, with a stricter per-client limit
on sign-in, so one client cannot lock out others or block GitHub's webhooks. The
limits are process-local; for multi-replica deployments add distributed edge rate
limiting.

The client address comes from `X-Forwarded-For`, counted from the right by
`TRUSTED_PROXY_HOPS` (the number of reverse proxies in front of the API):

- `1` (the Compose default): only the bundled Nginx is in front.
- `2`: an external TLS proxy forwards to the bundled Nginx. That proxy must
  append the client address to `X-Forwarded-For`.
- `0`: the API is reached directly, e.g. `pnpm dev:api`; the connection address
  is used.

Setting it too high lets clients choose their own rate-limit bucket by forging
the header. Setting it too low makes every client behind the outer proxy share
one bucket.
Go/Nginx access logs omit query parameters; the callback's Nginx error logging is
disabled to prevent code leakage. Configure any external TLS proxy to redact OAuth
callback query parameters as well. Never log request cookies or authorization headers.

A bounded cleanup runs every fifteen minutes for expired attempts/sessions and
90-day audit/webhook-delivery retention. Audit events contain no provider tokens.
Use a least-privilege runtime database role and a separate migration role in
production; the bundled development PostgreSQL user is the database administrator.

### PostgreSQL auth integration tests

Set `AUTH_TEST_DATABASE_URL` to a disposable PostgreSQL database and run:

```sh
go test -race -v ./apps/api/internal/auth
```

Tests create an isolated schema inside a transaction, apply the auth migration,
and roll the transaction back. GitHub is mocked; no real account or repository
is modified. Tests cover callback/PKCE, state replay/binding/expiry, CSRF,
repository authorization, disabled users, session isolation/revocation, token
refresh persistence, and signed webhook revocation. Without the variable these
PostgreSQL tests are skipped; unit and frontend tests still run under `pnpm check`.

To scan Go dependencies against the current vulnerability database:

```sh
go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...
```
