# Single-Machine Fly pilot

The Fly image serves the compiled web client and API on one origin. It runs as a non-root user and uses a private Managed Postgres connection. The release Machine runs migrations before rollout. Compose retains its separate Nginx proxy.

## Operator checklist

1. For a new deployment, use your own app name, region and matching HTTPS origin in `fly.toml`. Attach a fresh database as `DATABASE_URL` using `fly mpg attach` with `--hide-connection-string`. Review the price before provisioning.
2. Follow the [GitHub App guide](guide.md#github-app-settings). Add the production callback ending in `/api/auth/github/callback`. The webhook endpoint ends in `/api/auth/github/webhook`. Each deployment needs revocation events. Use a separate GitHub App for independent environments or a trusted relay that preserves the signed payload.
3. Supply deployment credentials via Fly Secrets. Use the GitHub App credentials, webhook secret, a unique persistent encryption key and explicit GitHub user IDs. Keep registration restricted. Preserve the encryption key through redeploys. Supply Sprites and Claude credentials only for trusted operators. Configure repository-specific providers in the UI.
4. Run `pnpm check`, then `fly config validate` and `fly deploy --local-only --ha=false`. Verify `fly status`, HTTPS, `/readyz`, anonymous rejection at `/api/workspaces`, and signed-in private repository access. Test with synthetic incidents before sharing sensitive data.
5. Check `fly billing` and `fly billing credits`. Idle auto-stop pauses background monitoring. An incoming request wakes the Machine. For an always-on worker, revisit costs and memory headroom before changing the minimum Machine count.

This configuration prioritizes rehearsal cost. There is one app Machine and the release and runtime share the attached database credentials. Use separate least-privilege roles and verify backup restoration before a broader rollout. A stopped app can still incur storage and database costs. Alerts do not impose a spending cap.
