# SignalOps operator guide

[Overview](../README.md) · [Architecture](architecture.md) · [Docker](#self-host-with-docker) · [Development](#local-development) · [Authentication](#github-authentication) · [Workspaces](#workspaces) · [Connectors](#signals-and-connectors) · [Rehearsal](#rehearse-without-credentials)

Run commands from the repository root.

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

Requires Go 1.27.5+, Node 26+, and pnpm 12.30.1. Configure `.env` as above, then:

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

Create sequential pairs such as `000011_add_projects.up.sql` and
`000011_add_projects.down.sql` in `apps/api/migrations`. SQL is embedded at build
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
installation discovery, and multi-tenant workspaces are implemented;
telemetry ingestion and background investigations are not implemented yet.

## GitHub authentication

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
- Repository permissions: **Metadata: read-only** is sufficient for connecting
  repositories.
  Request additional permissions only when implementing features that need them.
- Enable webhooks and set the webhook URL to your public HTTPS `APP_BASE_URL`
  plus `/api/auth/github/webhook`. Local webhook tests require a secure tunnel.
- Configure the same random webhook secret in GitHub and the API. The handlers
  process `github_app_authorization`, `installation`, and
  `installation_repositories` events, including authorization revocation,
  installation deletion/suspension, and removed repositories.
- Subscribe to the **Repository** event so renames, visibility changes, deletions,
  and transfers reach the workspaces that own the repository.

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
6. Pick an installation and connect repositories to the active workspace. Every
   connection revalidates access with GitHub and persists server-provided
   metadata, never client-provided metadata.
7. Session security supports revoking individual browsers and signing out all
   browsers. This revokes SignalOps sessions, not the GitHub App authorization.

### API and security operations

- Public: `GET /api/auth/config`, `GET /api/auth/github/start`,
  `GET /api/auth/github/callback`, signed `POST /api/auth/github/webhook`.
- Session: `GET /api/auth/me`, `GET /api/auth/sessions`.
- CSRF-protected: `POST /api/auth/logout`, `POST /api/auth/logout-all`,
  `DELETE /api/auth/sessions/{id}`.
- GitHub: `GET /api/auth/github/install`, `GET /api/auth/github/installations`,
  `GET /api/auth/github/repositories?installation_id=...`.
- Per-user selection (superseded by workspace repositories, no longer used by the
  UI): `PUT /api/auth/github/repositories/{id}` with `{"installation_id":42}`;
  `DELETE` the same path to deselect. These do not affect any workspace.

`401` means no valid SignalOps session. `403` means admission/CSRF/resource access
was denied. `409` with `github_reauthorization_required` means sign in again to
reconnect GitHub. Provider/database outages are errors, not anonymous sessions.
OAuth tokens are refreshed under a database row lock and rotated credentials are
persisted before reuse. Signed webhook deliveries are deduplicated. Keep webhook
delivery healthy so GitHub authorization revocations promptly revoke local sessions.

Auth and workspace routes are rate limited per client address, with a stricter per-client limit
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

## Workspaces

A workspace owns repository associations, members, and an audit history. Users can
belong to many workspaces, a workspace can use several GitHub installations, and
the same repository can be connected to more than one workspace.

- Signing in creates a personal workspace when the user belongs to none. It runs
  inside the login transaction, so concurrent first logins cannot create two.
- Slugs come from the name (the GitHub login for personal workspaces). A collision
  gets `-2` to `-10`, then a hash suffix. Slugs never change on rename.
- The last active workspace is stored per user and tied to the membership by a
  foreign key: losing the membership also clears the preference.
- Deleting a workspace requires its slug and removes its memberships, repository
  associations, and audit history. Nothing changes on GitHub.

Backend code lives in `apps/api/internal/workspace`; the GitHub client shared with
authentication is `apps/api/internal/integrations/github`.

### Roles

| Action                                          |     Owner      | Admin | Member |
| ----------------------------------------------- | :------------: | :---: | :----: |
| View workspace, members, connected repositories |      yes       |  yes  |  yes   |
| View workspace and repository activity          |      yes       |  yes  |  yes   |
| View membership and ownership activity          |      yes       |  yes  |   no   |
| Edit name and description                       |      yes       |  yes  |   no   |
| Connect and disconnect repositories             |      yes       |  yes  |   no   |
| Add and remove members                          |      yes       |  yes  |   no   |
| Add and remove admins, change roles             |      yes       |  no   |   no   |
| Transfer ownership, delete the workspace        |      yes       |  no   |   no   |
| Leave the workspace                             | after transfer |  yes  |  yes   |

There is exactly one owner, enforced by a unique index. Ownership only moves
through a transfer, which makes the previous owner an admin. PostgreSQL refuses to
delete a user row while the user still belongs to a workspace.

Every request checks the session, the user's status, and the membership. Mutations
lock the workspace row and check the role again inside their transaction, so a
revocation or transfer that commits first always wins. Non-members get `404` for
any workspace, existing or not; members without the required role get `403`.

Members are added by GitHub username. The API asks GitHub for the account's numeric
ID and matches that against existing SignalOps users, because stored usernames go
stale after a rename. Someone who has never signed in cannot be added; email
invitations are not implemented.

### Repository authorization

Workspace roles and GitHub access are separate checks, and connecting a repository
needs both: an owner or admin role, plus live confirmation from GitHub that _that
user_ can access the repository through the chosen installation.

- Members see the names and status of connected repositories, including private
  ones. That grants no access to repository contents.
- OAuth tokens stay private to their user and are never used for another member.
- An association belongs to the workspace. It remains when the person who added it
  leaves, and stores the installation and repository IDs. A future worker can use
  those to request an installation token scoped to that one repository, without any
  user's session. It must require `active` status and treat GitHub's answer, not the
  stored row, as the authorization. No such worker exists yet.

| Status         | Set when                                                            | Recovery  |
| -------------- | ------------------------------------------------------------------- | --------- |
| `active`       | GitHub confirmed access while connecting                            |           |
| `inaccessible` | The installation was suspended                                      | Reconnect |
| `disconnected` | The installation or repository was removed, deleted, or transferred | Reconnect |

Access is never restored automatically, not even after an unsuspend: reconnecting
revalidates with GitHub. Status and renames rely on webhook delivery, so a local
instance without a public webhook URL does not notice them until a reconnect.

### Workspace API

All endpoints need a session. Mutations also need the exact Origin and
`X-CSRF-Token`. Errors are `{"error":"code"}`.

| Endpoint                                                  | Body or query                                       |
| --------------------------------------------------------- | --------------------------------------------------- |
| `GET /api/workspaces`                                     |                                                     |
| `POST /api/workspaces`                                    | `name`, `description?`                              |
| `GET /api/workspaces/{id}`                                |                                                     |
| `PATCH /api/workspaces/{id}`                              | `name?`, `description?`                             |
| `DELETE /api/workspaces/{id}`                             | `confirm_slug`                                      |
| `GET /api/workspaces/{id}/members`                        | `?limit` (max 100), `?cursor`                       |
| `POST /api/workspaces/{id}/members`                       | `username`, `role?` (`member` or `admin`)           |
| `PATCH /api/workspaces/{id}/members/{userID}`             | `role`                                              |
| `DELETE /api/workspaces/{id}/members/{userID}`            | your own ID leaves the workspace                    |
| `POST /api/workspaces/{id}/transfer-ownership`            | `user_id`                                           |
| `GET /api/workspaces/{id}/repositories`                   |                                                     |
| `POST /api/workspaces/{id}/repositories`                  | `repository_id`, `installation_id`; also reconnects |
| `DELETE /api/workspaces/{id}/repositories/{repositoryID}` |                                                     |
| `GET /api/workspaces/{id}/audit-events`                   | `?limit` (max 100), `?cursor`                       |
| `PUT /api/auth/active-workspace`                          | `workspace_id`                                      |

Paginated responses carry `next_cursor`, which is `null` on the last page.

### Migration 000003

The up migration gives every existing user, including disabled ones, a personal
workspace and copies their repository selections into it. Users are processed
oldest first, so slug suffixes are deterministic. Each workspace contains only its
owner, so nobody gains access. It adds tables only; authentication tables and
`selected_repositories` are not modified.

The down migration drops the workspace tables. **Workspaces, memberships,
connections, and audit history created since the upgrade are lost**, and repositories
connected through the UI are not copied back to `selected_repositories`. Running the
up migration again recreates personal workspaces from the old selections only. Back
up the database first, and roll back the application together with the schema: this
API version reports not ready below version 3.

## PostgreSQL integration tests

Set `AUTH_TEST_DATABASE_URL` to a disposable PostgreSQL database:

```sh
docker run --rm -d --name signalops-test-pg -e POSTGRES_PASSWORD=test \
  -p 127.0.0.1:55432:5432 postgres:alpine
export AUTH_TEST_DATABASE_URL='postgres://postgres:test@127.0.0.1:55432/postgres?sslmode=disable'
go test -race ./...
docker stop signalops-test-pg
```

Most tests create a schema inside a transaction, apply the migrations, and roll
everything back. Concurrency tests need several connections, so they commit to a
randomly named schema and drop it afterwards. GitHub is mocked; no real account or
repository is contacted. Without the variable these tests are skipped; unit and
frontend tests still run under `pnpm check`.

To scan Go dependencies against the current vulnerability database:

```sh
go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...
```

## Repository intelligence

For a trusted personal deployment, give the GitHub App **Contents (read-only)**
and approve the new permission on the installation. Set `SPRITES_TOKEN` and
`CLAUDE_CODE_OAUTH_TOKEN` (from `claude setup-token`) in the API environment.
Keep both out of source control. `CLAUDE_CODE_MODEL` optionally selects the
model: any alias or full model name the Claude Code CLI accepts for that
subscription (`haiku`, `sonnet`, `opus`, ...); it defaults to `haiku`. Restrict login with `AUTH_ALLOWED_GITHUB_IDS`.
This integration uses the operator's credentials for all workspace managers.
Leave it disabled on public deployments. It requires Python 3.9+ and Claude Code
on the Sprite PATH. Rebuild the API and apply all migrations before starting it.

Open a connected repository's **Repository intelligence** panel. An owner or
admin can select **Analyze repository**. POST to
`/api/workspaces/{workspaceID}/repositories/{repositoryID}/analysis` returns
202 with a job ID and pinned commit SHA. GET returns the latest status and
last successful memory with its own SHA. Both require current GitHub access.
The panel polls while the job is queued or running. Concurrent requests share
one active job per workspace repository. Disconnecting deletes the history.

The API sends the full GitHub source archive (24 MiB compressed maximum) to
a disposable Sprite. A Python script reads regular files without unpacking
or executing them. Claude receives up to 500 paths and 24 excerpts of up to
5,000 bytes each with tools disabled. File filters cannot guarantee removal
of secrets. Only analyze code you can share with both services. Summaries
are partial, model-generated and stored in PostgreSQL. Review them before use.

One worker runs per API process. Interrupted runs fail after 12 minutes with
a worker online. Retry manually. Check the Sprites dashboard for orphaned
`signalops-` instances after a crash or cleanup warning. Rolling migration 4
back drops all analysis jobs and summaries.

## Signals and connectors

Apply migrations through version 14 and restart the API. Connect a GitHub repository. In **Integrations → Add integration**, choose a provider, select the project and repository, and enter a
unique secret. Owners and admins manage connections. All workspace members can read
the latest 100 grouped signals across active repositories. Titles may contain private
data. Redact upstream and send only what the whole workspace can see.

Copy the displayed endpoint (`POST /api/ingest/{sourceID}`). Use the externally
reachable HTTPS origin for hosted providers. Keep credentials out of URLs. Use
a separate source and secret per stream. Deleting the source or disconnecting its
repository deletes its receipts, signals and investigation links. Recreate a
source to change its mapping or credentials.

### Native inputs

- **Sentry** — create an internal integration subscribed to issue webhooks. Enter
  its client secret for HMAC verification. Choose the project by ID or slug.
  Optional Cloud discovery uses a separate, one-time bearer token with project
  list access and shows the first page. Manual IDs also work for self-hosted
  Sentry. Set the integration URL to the generated endpoint. Use a dedicated
  integration per mapping. Only matching `data.issue.project` deliveries are accepted.
- **Grafana** — use an Alerting webhook contact point with bearer authorization.
  Each alert needs a fingerprint, start time and summary or alert name.
- **PostHog** — use a webhook destination sending an event object with
  `uuid`, `event` and optional `properties.$exception_type`, directly or nested
  under `event`. Set the Authorization header.
- **OpenTelemetry** — use a logs-specific OTLP/HTTP endpoint, uncompressed JSON
  with string bodies. Configure the full URL, including the source ID. Traces,
  metrics and protobuf are outside this adapter.

Except for Sentry, set `Authorization: Bearer <source secret>`. Generate 32 random
bytes locally (for example, `openssl rand -hex 32`). Store the value in a secret
manager. Source credentials are encrypted with the API encryption key. Each
request accepts up to 1 MiB and 100 events.

### Custom webhooks and MCP

For a custom webhook, test with the full source endpoint in `SIGNALOPS_URL`
and your bearer secret in `SIGNALOPS_TOKEN`:

```sh
curl --fail-with-body "$SIGNALOPS_URL" \
  -H "Authorization: Bearer $SIGNALOPS_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"id":"delivery-1","title":"Parcel lookup timeout","severity":"error","fingerprint":"parcel-lookup"}'
```

Refresh Signals. Repeating a delivery ID is a no-op. A different ID with the same
fingerprint increments the count. Omit the fingerprint to group by normalized
title. Sentry counts distinct signed payloads, Grafana counts distinct alert
transitions, and OTLP counts distinct JSON records. Counts reflect deliveries,
not the incident totals reported by providers. Times refer to receipt. Receipts
and groups persist until disconnection. Plan for database growth.

For local MCP choose **Custom MCP server → Use my own local bridge** and set the same two environment variables
locally. Run `uv run tools/mcp_bridge.py config.json` on a trusted machine.
The optional Python client calls one explicitly selected tool on a local stdio
or remote Streamable HTTP server. Example for a tool returning a list in
`result.items`:

```json
{
  "url": "https://mcp.example.org/mcp",
  "tool": "list_errors",
  "arguments": { "limit": 50 },
  "items": "result.items",
  "fields": { "id": "id", "title": "message", "severity": "level", "fingerprint": "group.id" }
}
```

Set `MCP_TOKEN` for a remote bearer-authenticated server. For stdio, replace
`url` with `"command": "your-server", "args": [], "pass_env": ["PROVIDER_TOKEN"]`.
Only use locally reviewed configurations and read-only tools. The bridge runs
commands with your local privileges. Never accept command configuration from
webhooks or workspace users. Map structured content or one JSON text block.
Paths use dot-separated keys or list indexes. Provide stable delivery IDs.
Run once per scheduled interval with your own scheduler. The bridge does not
auto-discover tools, perform OAuth, follow pagination or run a background daemon.
Test with `uv run --with mcp==1.30.0 tools/test_mcp_bridge.py`.

### Incident correlation

Apply migrations through version 14 before starting this API. Each pre-existing signal group starts in
its own open incident. Under **Incidents → Correlation settings**, owners and admins
can tune grouping, reopen behavior and optional AI review. Members can read the
board. Changes apply to future deliveries. The board lists the 100 most recently
updated incidents and the 50 most recently observed groups per incident.

All connectors share the same ingestion and matching path. Generic webhooks and MCP
accept these optional normalized fields. For MCP, map the paths in **Integrations**
using the existing field mapping editor. For example:

```json
{
  "id": "id",
  "title": "message",
  "service": "resource.service",
  "environment": "deployment.env",
  "release": "deployment.version",
  "trace_id": "trace",
  "endpoint": "http.route",
  "error_type": "exception.type",
  "timestamp": "observed_at",
  "attributes": "safe_labels"
}
```

Use RFC 3339 timestamps, route templates and at most 12 explicitly safe string
attributes. Query strings and fragments are stripped from endpoints. Never map
credentials, personal data or unfiltered headers. Normalized metadata is visible
to workspace members. Native adapters read supported fields from Grafana labels,
PostHog properties, Sentry issues and OTLP resource/log attributes. Set fallback
service, environment and release under **Integrations → Incident defaults** for
any source. Incoming values take precedence.

- Deliveries remain deduplicated by source and delivery ID. A source fingerprint
  is grouped separately per environment. Repeat deliveries keep manual assignments,
  reopen resolved incidents by default and leave dismissed incidents closed.
- New groups compare against up to 250 recent open or investigating groups within
  30 minutes of event time (receipt time when absent). The highest score of at
  least 75 wins. Equal scores favor the most recently observed candidate, then ID.
  A matching trace scores 100. Otherwise add 75 for an identical title ignoring
  case, 35 for service, 40 each for endpoint and error type, 10 for release and
  15 once for shared attributes. Scores cap at 100 and are heuristic points.
- Cross-environment and cross-repository grouping are off by default, including
  manual merges. Workspace boundaries always apply. Split moves one full signal
  group into a new open incident. Merge keeps the destination status. Timeline
  rows show the latest event in each group, its total count and grouping reason.
- Choose **Investigate incident** on a timeline entry to use its linked repository,
  pinned memory and up to eight other linked groups in that repository. For an
  incident spanning repositories, run one investigation per repository. The
  optional AI review asks Claude to assess grouping and suggest splits in that
  manual run. It never auto-merges, starts a paid run or publishes issues.
  Reports remain private to the requester under the existing access checks.

Rolling back migration 9 removes grouping, settings, labels and incident links.
The original signal records and investigation reports remain.

### Manual investigation

Run repository analysis first. **View saved context** verifies
current GitHub access and records the user, timestamp and latest successful
analysis ID. The UI highlights matching words and warns if HEAD moved. Only the
requesting manager receives repository context. This action uses no model
credits, makes no diagnosis and creates no external tickets.

To add another native provider, register verification and decoding functions in
`apps/api/internal/signals`, add a provider option to the Integrations form and test
the payload contract. The API owns tenant routing, validation, atomic receipt
deduplication and grouping for every provider.

### AI investigation

For trusted deployments only, use the same GitHub App, Sprites and Claude credentials
as repository intelligence. Restrict logins to trusted users. The operator's subscription
pays for all managers' calls. Apply all migrations, restart the API, analyze the linked
repository and ingest a signal. Open **Signals → AI investigation → Investigation settings**.
Enable the linked repository, save, then choose **Run investigation**.

- Each repository starts disabled. Choose Haiku (default), Sonnet or Opus, set a
  30–600 second timeout and a 16–128 KiB serialized prompt limit, and optionally add
  product context and instructions (4,000 UTF-8 bytes each). The defaults are
  180 seconds and 64 KiB. Authorized managers share encrypted settings.
- The workspace budget defaults to ten submissions per UTC day, adjustable from
  1 to 100 across its repositories. Retries and failures count. Duplicate clicks
  share an active job. This controls submissions, not provider spend.
- Each run pins GitHub HEAD and the latest successful memory for that installation.
  The worker combines the group's normalized fields, up to eight nearby groups
  from that repository within 24 hours, sampled memory and up to 24 ranked source
  prefixes (5,000 bytes each). Context can be shortened to fit. File filtering
  cannot guarantee removal of secrets. Only use data you can share with Fly and Claude.
- The Sprite runs Claude with tools disabled. It receives a bounded prompt and
  the Claude credential. It receives no repository archive or connector tokens.
  Suggested steps are untested. Excerpts are sent with numbered lines, and a
  report is rejected unless every citation names a nonblank line that was sent.
  A valid line reference does not establish causality, and the model can still
  overstate its confidence.
- A failed run stores a fixed code, never provider output: `claude_auth` (the
  subscription token was rejected; run `claude setup-token` again),
  `claude_limit` (subscription usage limit), `claude_unavailable` (no Claude
  Code on the Sprite image), `claude_failed`, `agent_failed` (the Sprite could
  not be created or reached), `timeout`, `invalid_report`, `snapshot_failed`,
  `github_access`, `access_revoked`, `settings_changed`, `context_limit`,
  `save_failed` and `interrupted`. Every failed run counts toward the daily
  budget and can be retried.
- Managers with current GitHub access can see their own ten latest runs per signal.
  Reports persist in PostgreSQL until their signal or analysis is deleted.
  Saving settings invalidates outstanding results for that repository. An already
  running provider call may still incur costs. Jobs queued over 30 minutes or
  running over 12 minutes are marked interrupted. Retry manually.
- `GET`, `PUT` and `POST` on `/api/workspaces/{workspaceID}/signals/{signalID}/investigations`
  read the view, update settings and enqueue a job respectively. The scheduler can also enqueue eligible incidents.

Run `go test -race ./apps/api/internal/workspace -run 'TestInvestigation|TestDiagnos|TestSample|TestPrompt' -count=1 -v`
with `AUTH_TEST_DATABASE_URL` for the mocked worker regressions: failure codes,
budgets, concurrent admission, revalidation before saving, context selection
and the Sprite program run against a stand-in Claude CLI (needs `python3`).
`TestInvestigationTimeout` waits for the 30 second minimum; pass `-short` to skip it. For one billable
Haiku run against synthetic data, also export `SPRITES_TOKEN` and `CLAUDE_CODE_OAUTH_TOKEN`
and run `SIGNALOPS_LIVE_INVESTIGATION=1 go test ./apps/api/internal/workspace -run '^TestLiveSignalInvestigation$' -count=1 -timeout=5m -v`.
Confirm the individual test passed rather than skipped. Rolling back migration 8
deletes investigation settings, budgets and reports.

### Gather evidence across sources (Milestone 11)

Under **AI investigation → Investigation settings**, enable **Gather evidence from other sources**. This repository setting starts off. Manual and scheduled investigations use the same read-only search of normalized signals already ingested. No new provider requests, credentials or investigation credits are needed for the search.

SignalOps considers the latest 100 observations within 30 minutes either side of the triggering observation, from other sources in the same workspace, repository and environment. Missing environments match only other missing environments. Only separate open or investigating incidents qualify. An exact trace match ranks first, followed by service plus endpoint, then service plus release. Newer observations break ties. The worker selects up to three groups without changing incident membership.

The report shows which matches fit after current evidence and code. Claude receives the signal ID, title, provider kind, observation time and reason. The lookup does not copy raw trace IDs, attributes or event bodies. Titles can still contain sensitive information. A match suggests a lead, not a root cause.

**Demo walkthrough** — Use a test repository with completed analysis, two generic webhook sources, and critical-only monitoring. Enable evidence gathering before delivery. Send the first event to one source and the second to the other with distinct delivery IDs. Use the default correlation threshold of 75 so service and release alone leave the incidents separate.

```json
{
  "id": "demo-pool-1",
  "title": "Connection wait time rising",
  "severity": "warning",
  "service": "checkout",
  "environment": "demo",
  "release": "v42"
}
```

```json
{
  "id": "demo-pay-1",
  "title": "Payment requests timing out",
  "severity": "critical",
  "service": "checkout",
  "environment": "demo",
  "release": "v42"
}
```

Wait for the minute scheduler and open the critical incident’s investigation. Look for **Automatic**, then **Evidence from other sources** and **Same service and release**. Compare the diagnosis with the pinned source lines before reviewing the draft. Leave publication unchecked. These synthetic events demonstrate matching, not an actual outage.

### Rehearse without credentials

From the repository root, install the workspace dependencies with `pnpm install --frozen-lockfile`. Install uv and Google Chrome or Chromium. Set `CHROMIUM_PATH` if the browser is outside its standard location.

```sh
pnpm demo --check
pnpm demo
```

The first command builds the real web client and checks four scenarios in headless Chromium. The second opens an isolated browser with a **REHEARSAL** bar. Run the check once with network access to cache Playwright. The demo uses in-memory responses for GitHub, SignalOps APIs, MCP and Claude. It needs no Docker stack, account, connector or API key. The source links show a simulated file. Publication and unsupported changes are blocked. Closing the tab discards the session.

**90-second walkthrough**

1. Choose **Full evidence** and open **View timeline**. The gateway recorded 37 timeouts and PostHog recorded 12 stalled confirmations. Expand signal metadata to show the common checkout release and production environment.
2. Set **Incident status** to investigating. Click **Investigate incident** under the gateway event, then **Run investigation**. Let the history refresh automatically.
3. Follow **reserve.go:6**. The expired-cart branch exits before cleanup is registered. Return to the report and point out that all 40 connections were busy. Explain why the team would replay expired carts in staging before changing production.
4. Open **Review issue draft** and check the numbered links. Leave approval unchecked. Set the incident to resolved to demonstrate the workflow, then choose **Reset demo** to restore the open incident.

Switching scenarios resets the session. Reopen the timeline and investigation after each switch.

| Scenario       | What to show                                                                                                                                           |
| -------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------ |
| MCP offline    | Run the investigation. The timeline explains the missing lookup and the low-confidence report retains code citations without claiming pool saturation. |
| Worker timeout | Choose **Investigate again**. Open the last completed report without using another run. **Retry investigation** recovers on the next attempt.          |
| Budget spent   | The fifth run exhausted the daily allowance. The run button stays disabled while the previous report remains readable.                                 |

For separate backend verification, set `AUTH_TEST_DATABASE_URL` to a disposable PostgreSQL database and run `go test -race -count=1 -v ./apps/api/internal/workspace -run '^Test(EvidenceDemo|InvestigationMCP|InvestigationTimeout|InvestigationBudgetAndConcurrency)$'`. These tests exercise the application worker with simulated providers. Live acceptance still requires a signed-in private repository and an approved real connector.

### Two-minute investigation demo

1. **Start with the symptom.** Open an incident in the demo repository. Show the service, environment and observed time. Use a recent completed investigation for rehearsal. Each new run consumes workspace budget.
2. **Explain the diagnosis.** Read the hypothesis and confidence, then pick one numbered observation. Follow its source link to the exact commit and line. A signal citation shows the provider, title and timestamp. The server validates that cited lines and signal IDs were supplied to the model. A valid citation alone cannot establish causality.
3. **Show the limits.** Compare signals supplied with those cited. Open the timeline and explain skipped or failed lookups. Earlier reports can have report-level links only. If a run fails, use **Open last completed report** when available. Check its revision and date before relying on it. Retry only after addressing the failure and checking the daily allowance.
4. **Hand off safely.** Explain how to test the hypothesis. Open the issue draft and check the numbered links. Review model text for private details. Stop before publication during rehearsals.

### Read-only MCP evidence and investigation timeline

Apply migration 15. Both the repository and the managed connection must opt in. Existing connections and legacy profiles stay off.

1. Under **Integrations → Manage in Sprites**, use a workspace connection with a provider-enforced read-only credential. Discover a trusted tool, review its fixed arguments, then map `id`, `title`, `service`, `environment` and an RFC 3339 `timestamp`. Limit the upstream result to 100 rows. Keep sensitive data out of mapped titles.
2. In **Investigation access**, enter the exact service and environment, such as `checkout` and `demo`. Review the tool and save. To revoke access, save the mapping again with both fields blank. Pausing scheduled ingestion alone does not revoke investigation access.
3. As the same manager, set **Investigation settings → Read-only MCP lookup** to 5–60 seconds, at most half the investigation timeout. Set zero to disable. Use the webhook walkthrough above, then open the investigation timeline to check the lookup outcome and evidence.

On manual and automatic investigations the worker matches the triggering signal to this manager’s approved connections in the same workspace and repository. It skips the triggering source and chooses at most one match in source ID order. Only the saved arguments are used. Neither model output nor signal text can choose a command, URL or argument. The Sprite rechecks the tool catalog for a single matching tool with `readOnlyHint: true` and no affirmative destructive hint. Annotations rely on the server telling the truth. Use read-only provider permissions to enforce that boundary.

The lookup shares MCP concurrency and daily limits. An admitted attempt costs one MCP run even if it fails. Execution uses at most half the remaining investigation time up to the configured budget. Sprite deletion has a separate cleanup deadline. Missing approvals, quota, tool failures and timeouts leave the investigation able to continue. Up to three matching titles and observation times within 30 minutes can enter the prompt. Results do not create new signals. The timeline records completed stages, match counts and the diagnosis start, including when a later step fails.

For an optional paid Sprite smoke test, export `SPRITES_TOKEN` and run `SIGNALOPS_LIVE_MCP=1 go test -count=1 ./apps/api/internal/workspace -run '^TestLiveReadOnlyBridge$'`. It starts a synthetic read-only MCP server inside a disposable Sprite. Rolling back migration 15 drops lookup approvals, investigation timelines and evidence-specific MCP run rows. Daily usage and audit records remain.

### Persistent incident memory

Apply migrations through 14 and open **AI investigation → My incident memory**.
This personal preference starts off. It affects your manual runs and automatic
runs under your account. Saving it leaves shared monitoring ownership and
the daily budget unchanged.

- **Local** compares distinct title words longer than two bytes, with recent
  reports first for ties. No additional service is required.
- **Pinecone via Fly Sprites** (experimental) runs the same title reranking
  request inside a dedicated disposable Sprite. In Fly, add Pinecone under
  Sprites → Connectors, supply the key there and disable Allow all sprites.
  Restrict the connector to the personal `so-pc-…-` prefix shown in the UI.
  Use the gateway base from Fly's API Usage example, for example
  `http://sprite.internal/v1/gateway/pinecone/<id>` on Sprites 2 or
  `https://api.sprites.dev/v1/gateway/pinecone/<id>` on Sprites 1.
  The gateway must forward POST `/rerank`. Verify this on your organization
  before relying on it. Only titles and ranking options go to this Sprite.
  An unavailable route uses local matching, never the direct key. The search
  takes at most 15 seconds or a quarter of the remaining budget. Fly and
  Pinecone charges may apply. Changing providers removes the old credential.
  Rolling back migration 14 switches gateway users to Local.
- **Pinecone direct** uses the hosted [rerank API](https://docs.pinecone.io/reference/api/2026-04/inference/rerank)
  with `bge-reranker-v2-m3`. Enter a Pinecone key in the password field.
  No vector index is required. Each run with candidates sends the current and
  candidate titles (up to 240 bytes each) to Pinecone. Titles may contain
  sensitive information and usage can incur charges. Provider errors or a
  three-second timeout fall back to local matching. A blank field preserves
  an existing encrypted key. Local and Off delete it.
- The durable source is PostgreSQL investigation history. Both modes select
  from the latest completed reports for up to 20 distinct other incidents
  in your workspace, repository and GitHub installation. Up to three
  hypotheses and proposed fixes enter Claude's prompt as unverified context
  after current evidence fits. Reports show which titles and revisions were
  supplied. Deleting a source report excludes it from future recall. Existing
  reports retain their historical attribution.
- Rollback removes personal preferences and encrypted keys, preserving reports.

For a paid gateway smoke test, grant a separate test connector only
`so-pc-bd9275f16fdd6fa74ff9f5f5-`. Export `SPRITES_TOKEN` and
`TEST_PINECONE_GATEWAY` (base URL without `/rerank`). Run
`go test -count=1 -v ./apps/api/internal/workspace -run '^TestLivePineconeSprite$'`.
Remove the temporary grant afterwards. No direct Pinecone key is needed.

### Optional Exa search through the Fly Sprites connector

1. In **AI investigation → Investigation settings**, copy the repository's
   generated `so-exa-…-` prefix. In Fly's organization dashboard, add an
   **Exa** connector under **Sprites → Connectors**. Enter the Exa API key
   only in Fly. Turn off **Allow all sprites** and grant only that exact
   prefix. Never grant general MCP or investigation Sprites access.
2. Paste the gateway URL from Fly's API Usage example into SignalOps.
   Sprites 2 uses `http://sprite.internal/v1/gateway/exa/<connection_id>`
   and Sprites 1 uses `https://api.sprites.dev/v1/gateway/exa/<connection_id>`.
   Select the URL matching your organization. See [Fly connectors](https://fly.io/sprites/ecosystem/#connectors).
3. Save a public query such as `PostgreSQL connection pool timeout troubleshooting`.
   Each manual or automatic investigation attempts one paid search for this
   fixed query in an additional disposable Sprite. Anyone who can manage
   the repository's settings can change the query. Clear both fields to disable.
4. Run an investigation. Check **Exa · external background** for HTTPS links.
   Up to three results supply untrusted background for Claude. SignalOps
   sends no incident, code or Claude token to the search Sprite. Search
   failure is shown separately and local diagnosis continues within the
   remaining timeout. The search may use up to a third of the investigation
   timeout, and never more than 20 seconds. Slow Sprite deletion can finish in
   the background. Local evidence takes priority over external context. If
   results do not fit, the report keeps the links and marks them as withheld
   from Claude. A search result is not evidence
   of the root cause.

For an optional live smoke test, grant a dedicated test connector the prefix
`so-exa-7fb876c7689ccf5bd3dbfb49-`, set `SPRITES_TOKEN` and `TEST_EXA_GATEWAY`
(base URL without `/search`), then run
`go test -count=1 -v ./apps/api/internal/workspace -run '^TestLiveExa$'`.
This creates a temporary Sprite and spends Exa credits. Remove the test grant afterwards.

### Always-on investigations

Apply migration 11. Under **Investigation settings**, enable AI and set
**Always-on investigations** to critical only or errors and critical. All
connectors use normalized signal severity. The default is manual only.
Saving starts a new monitoring window under the manager who saved the settings.
The same manager saving the same level again, for example to raise the daily
limit, keeps the window, so incidents waiting for budget still run. A new level
or a different manager starts a new window. Monitoring stops when that manager
is removed or loses the owner or admin role, and stays off until a manager saves
the settings again. Choose Off and save to stop scheduling. Existing runs still
count against the budget.

Every minute the API considers one qualifying open incident per repository,
prioritizing critical signals. Incidents must have been created after saving
and within the last 24 hours. The scheduler requires repository memory, current
GitHub access and workspace permissions. It shares the manual daily limit.
An incident with an existing incident investigation is skipped, including
failed runs. Retry failures manually. Open the incident as the saving manager
to review the report. The agent never publishes issues automatically.
Rolling back migration 11 removes monitoring settings and keeps investigation history.

### Monitoring status

Apply migration 12. Open **AI investigation** and choose **Refresh history**
to see the responsible GitHub login, activation time and latest scheduler scan.
The scan timestamp is shared across API replicas and measures successful
candidate discovery, including scans with no eligible incidents. It does
not verify GitHub access or model availability. A gap longer than three
minutes is marked overdue. Run history distinguishes automatic and manual
submissions. Migration 12 uses existing queue audit events to identify past
automatic runs. Rolling it back removes the heartbeat and labels.

### Automatic Linear publication

In **Investigation settings**, select **Error and critical incidents**, set a daily
limit and enter the Linear team UUID and a restricted API key. The encrypted
settings apply to this repository. Re-enter the key when saving. Existing
connections publish Sentry reports only. Select **Include all monitored sources**
to also publish automatic investigations triggered by Grafana, OpenTelemetry,
PostHog, MCP and custom webhooks. The team receives report text and code references.

Forward Grafana alerts or OTLP logs, or schedule an approved read-only MCP tool
to fetch log rows. For logs without severity, SignalOps recognizes markers such
as `panic:`, `level=error` and HTTP 5xx responses. Explicit log levels take
precedence. When all sources are enabled, automatic investigations can include
up to eight nearby signals. Cross-incident matches require the same workspace,
repository, service and environment, a different source, and an error or critical
signal within 15 minutes. Claude writes a short title alongside the diagnosis.

### Review and publish an issue

Apply migration 10. From a completed signal or incident investigation, open
**Review issue draft**. The browser uses the existing report to prepare Markdown
with observations, a hypothesis, proposed steps, suggested fix and pinned source
links. There is no extra model call. Edits are local until publication and are
lost on reload. Review the entire text, including mentions and private links,
before checking approval. Changes reset approval.

- **GitHub** publishes to the investigation repository using the signed-in
  manager's GitHub App user token. Grant the app Issues read and write and
  approve the updated installation permissions. The user also needs issue access.
- **Linear** requires a team UUID and a personal API key for that submission.
  Use a restricted key. The API sends it only to Linear and does not persist it.
  Choose a team authorized to receive the repository details.

The API checks manager permissions, ownership of the completed report and
live repository access. It reserves one publication per workspace, repository,
signal or incident, provider and destination. Repeating the same request as
the requester returns the saved link. Changing the text does not update an
existing ticket. This is local duplicate protection, not a search of the tracker.
An incident and its individual signals have separate publication scopes.
Merging incidents moves their publications to the destination incident. The
draft makes mentions, images and HTML from the report inert; anything typed
during review is sent as written. The editor lists what was already published
for the signal or incident. Only the publisher sees the link.

A definitive provider rejection (any 4xx except 408) releases the reservation.
A crash, ambiguous response or timeout leaves a reservation with no URL to
prevent accidental duplicates. Check the tracker first. If no issue exists, a
manager with a completed report for the same signal or incident can clear the
request from the editor after two minutes and publish again. If the issue does
exist, leave the reservation in place; record its link in `issue_publications`
by hand if needed. There is no automated retry.

To check Linear publication against a dedicated test team, export
`LINEAR_API_KEY` and `LINEAR_TEAM_ID` (for example from a git-ignored
`.env.e2e`) and run
`SIGNALOPS_LIVE_LINEAR=1 go test ./apps/api/internal/workspace -run '^TestLiveLinearIssue$' -count=1 -v`
with `AUTH_TEST_DATABASE_URL` set. It creates one real issue through the
publish handler, confirms a repeat returns the same link and that an unknown
team is refused. Cancel the issue afterwards. Normal test runs skip it. Rolling back migration 10
removes the local records but leaves external tickets intact.

### Managed MCP on Fly Sprites

Rebuild the API and apply migrations through version 14. Set `SPRITES_TOKEN` and
`MCP_OPERATOR_GITHUB_ID` (the deployment operator's numeric GitHub user ID)
and restart. That user must also be a workspace owner or admin. Under
**Integrations → Deployment-wide MCP policy**, approve exact trusted hostnames
and pinned packages. Both lists start empty. Changes apply across workspaces
without a restart. Approve only domains with trusted DNS and packages whose
code, dependencies and supported arguments you trust with connector secrets.

Defaults allow five MCP sources per workspace, 100 admissions per workspace and
1,000 across the deployment per UTC day. Adjust these in the same panel.
Discovery, manual and scheduled runs share the budget. Deletion does not refund
usage. Over-budget requests return HTTP 429 and scheduled runs skip admission.
Without a Sprite token you can still pause schedules.

1. Open **Integrations → Add integration → Custom MCP server** as a workspace
   owner or admin. Name the connection and choose an active GitHub repository.
2. For Streamable HTTP, enter a public HTTPS URL on port 443 without credentials,
   an explicit port, query or fragment. For stdio, choose npm or Python, provide a
   reviewed package with an exact version (e.g. `@team/server@1.2.3` or
   `team-server==1.2.3`), then enter arguments and required HTTPS hostnames one per line.
   The Sprite must have `npx` or `uvx` for the selected runner. Shell commands and
   arbitrary environment variables are not accepted.
3. Enter an optional scoped, read-only service token. The HTTPS client uses
   bearer authentication. A stdio process receives `MCP_TOKEN`. Do not put
   credentials in URLs, arguments or field mappings. Click **Connect and discover tools**.
   Creation and queueing are atomic. Managed setup generates its own webhook
   secret. To post from the standalone bridge, select the local option instead
   and supply a secret you control.
4. Review the tools under **Manage in Sprites**, select a trusted read-only tool
   and explicitly approve its use. Supply JSON arguments, a list path if needed,
   and a mapping such as `{"id":"uuid","title":"message","severity":"level"}`.
   Save and try **Run now** before enabling a schedule. The approval checkbox
   records your choice. It cannot guarantee a remote tool is read-only.
5. Use **Update schedule** to change frequency without replacing the mappings.
   Choose manual, 15 minutes, one hour, six hours or one day. Pause prevents
   future scheduling. Queued and active runs can finish. The API must be online.
   **Replace connection** replaces credentials and clears tool selection
   and scheduling. Removing a source deletes its settings, history and signals.

New server definitions, credentials, arguments and mappings are encrypted in the
workspace's existing MCP binding. They are never returned to the browser. The
Sprite must accept a network policy before the API sends the execution script.
The API verifies the installed allow rules and final deny rule by reading them
back before execution. It checks all DNS answers for public addresses before
provisioning and again before execution. These checks run on the API host and
cannot pin the addresses resolved inside Fly: treat them as an early refusal,
not as isolation. Isolation comes from the Sprite policy, which Fly enforces on
the host. It allows the Python dependency registries, the npm registry for npm
packages, and the configured endpoint or stdio hosts, then denies everything
else. Sprites domain rules take no port: an approved host is reachable over
HTTP and HTTPS, and every other port, protocol and direct IP connection is
refused. Fly resolves approved names itself and re-signs HTTPS with a CA unique
to the Sprite, so the worker passes the standard trust-store variables to stdio
servers. Fly does not document whether an approved name that resolves to a
private address is refused on Sprites 2, so approve only hostnames whose DNS
you trust. Use only trusted packages,
servers and workspace managers. Managers can incur costs, choose destinations and
run third-party code with the supplied connector credential.

Older connections created with `MCP_PROFILES` still resolve their deployment
profile. Keep it configured until each has been replaced through the UI. Those
older connections retain their existing execution policy and tool restrictions.

Each discovery or collection starts a disposable Sprite with Python 3 and
`uv`, runs the shared MCP client and requests deletion on exit. Only the
connector's token goes into the execution script. The API receives normalized
records over stdout, validates them and applies the existing deduplication rules.
No public callback, Claude token or model call is required. Server-side limits
include ten discovery pages, 100 records, 512 KiB of results and a five-minute
execution timeout. The dashboard shows ten recent runs and safe failure codes.
Records count includes retries. Check the Sprites dashboard for orphaned
instances after crashes or cleanup warnings. Rolling back migration 7 drops policy
and usage data. Rolling back migration 6 removes
managed schedules and history but preserves source webhooks and existing signals.

### Connector regression checks

After building the web app, run `python3 tools/check_connector_forms.py` with
Python Playwright and Chromium installed. The browser test mocks the API.
For a billable network check with `SPRITES_TOKEN` exported, run
`SIGNALOPS_LIVE_POLICY=1 go test ./apps/api/internal/workspace -run '^TestLiveSpriteNetworkPolicy$' -count=1 -v`.
This creates a temporary Sprite and requests deletion on exit. It checks an
approved host, an unapproved domain, unapproved ports, a direct IP connection
and a redirect to an unapproved host. To install and call small pinned npm and
Python reference servers under the same policy (two Sprites, canary token), run
`SIGNALOPS_LIVE_MCP=1 go test ./apps/api/internal/workspace -run '^TestLiveMCPConnectors$' -count=1 -timeout=12m -v`.
Run both after changing the policy shape or the worker program: the mocked
tests cannot tell whether Fly accepts a rule.
