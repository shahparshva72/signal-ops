# Project conventions

- Go module at the repository root; API entrypoints in `apps/api/cmd`.
- pnpm workspace with the React/Vite frontend in `apps/web`.
- Use Node 26+, Go 1.27+, pnpm 12.30.1, and current Docker Engine with Compose v2.
- Install with `pnpm install --frozen-lockfile`; run all local checks with `pnpm check`.
- TypeScript 7 uses `tsc`. Effect 4 schemas use `Schema.decodeUnknownEffect`.
- Shared frontend state uses `effect/reactivity` atoms and `@effect/atom-react` hooks under `RegistryProvider`. Define atoms in `apps/web/src/atoms.ts`. HTTP calls go through `request`/`requestJson` in `apps/web/src/api.ts`, which fail only with `ApiError` and are cancelled by fiber interruption (atom rebuild or registry disposal aborts `fetch` via the `Effect.tryPromise` signal); do not thread `AbortController`s by hand. Dependent atoms compose with `get.result(..., { suspendOnWaiting: true })`. Refresh the source atom for retries.
- Frontend tests use Node's test runner (`src/*.test.ts`), including isolated AtomRegistry tests for state transitions and cleanup.
- Format JS/TS/CSS/JSON/YAML with Oxfmt and Go with gofmt. Lint with Oxlint and go vet.
- SQL migrations are embedded in the migrate binary from `apps/api/migrations`; every migration needs an up and down file.
- `docker compose up --build -d --wait` runs database health checks, migrations, API readiness, then the web proxy.
- Docker images intentionally use current Alpine tags per project requirements. Review PostgreSQL major upgrades before pulling; never automatically delete the data volume.
- Docker verification requires a running daemon. Never print real `.env` values in command output.
- GitHub authentication uses a GitHub App user OAuth flow (not broad OAuth App repo scopes), `golang.org/x/oauth2`, PostgreSQL sessions, PKCE, and encrypted access/refresh tokens. Auth is disabled only when all core credentials are absent; partial configuration fails startup.
- Production requires an HTTPS `APP_BASE_URL`. Browser mutations require its exact Origin and a session-bound CSRF header. Never log OAuth query strings, cookies, or authorization headers, including at external proxies.
- Auth code lives in `apps/api/internal/auth`; frontend auth state lives in `auth-atoms.ts`. Repository selections are per-user preferences, never authorization grants; validate GitHub access for each future operation.
- `AUTH_TEST_DATABASE_URL` enables PostgreSQL integration tests. These create an isolated schema in an outer transaction and roll it back; GitHub endpoints are mocked. Ordinary `pnpm check` skips these tests without the variable.
- The API uses an egress Docker network to contact GitHub; the database stays on the internal backend network. Webhook signatures and delivery deduplication protect revocation handlers.
