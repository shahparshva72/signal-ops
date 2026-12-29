# SignalOps

**An incident investigation agent for the engineer on call.** SignalOps groups alerts, checks the code at a specific GitHub commit, and gives you a hypothesis you can test. Each report shows what the agent saw, which sources it cited, and where the investigation fell short.

[Run the demo](#run-the-demo) · [Architecture](docs/architecture.md) · [Self-host](docs/guide.md#self-host-with-docker) · [Recording script](docs/demo-script.md) · [Hack-mas submission](docs/submission.md)

## Why did checkout stall?

The gateway logged **37 timeouts**. Twelve payment confirmations stalled. The connection pool showed **40 of 40 connections busy**. In this sample incident, the agent finds a path where an expired cart returns before the database connection gets scheduled for cleanup.

That makes a leak plausible. To test it, replay expired carts alongside valid ones and watch whether the pool recovers. The report links to the exact return and cleanup lines so a reviewer can check the reasoning.

![Simulated checkout investigation showing the hypothesis, pinned source lines, MCP pool metrics and timeline](docs/checkout-demo.png)

## Run the demo

Use Node 26+, pnpm 12.30.1, uv, and Chrome or Chromium. Run these commands from the checkout that contains the demo.

```sh
pnpm install --frozen-lockfile
pnpm demo --check
pnpm demo
```

The check runs all four scenarios in headless Chromium. The interactive command opens an isolated browser. Select **View timeline → Investigate incident → Run investigation**, then follow a code link and open **Review issue draft**. Use **Reset demo** to start over.

| Choose         | Watch for                                                                                 |
| -------------- | ----------------------------------------------------------------------------------------- |
| Full evidence  | A pool metric and two source lines support a testable hypothesis.                         |
| MCP offline    | Code still supports a possible leak. Confidence falls because pool saturation is unknown. |
| Worker timeout | Open the last completed report for free, then retry with a fresh run.                     |
| Budget spent   | Review the previous report while new runs are blocked.                                    |

The rehearsal runs the built React client against simulated APIs. It needs no account, Docker stack, or paid provider. Publication is blocked. See the [walkthrough and browser prerequisites](docs/guide.md#rehearse-without-credentials).

## How a live investigation works

1. **Group the symptoms.** The Go API validates incoming signals and correlates them into workspace incidents. A manager can start a run or enable monitoring for qualifying incidents.
2. **Check access and budget.** The worker checks GitHub access, pins a commit, and gathers relevant signals. An optional read-only MCP lookup uses saved arguments and a separate time allowance.
3. **Investigate on Fly Sprites.** Claude Code runs in a disposable Sprite with a bounded prompt. Separate Sprites can use Fly's Exa connector for public background research or Pinecone for ranking prior incidents.
4. **Review the evidence.** SignalOps checks cited lines and signal IDs against the supplied context. It suggests reproduction steps without executing them. A person reviews the draft and approves publication to GitHub or Linear.

## Deploy and develop

Start with the [operator guide](docs/guide.md). The Docker stack includes PostgreSQL, migrations, the Go API and the web proxy. For live diagnosis, configure a GitHub App, restrict access to trusted users, connect a repository and complete repository analysis. Only use data you can share with the configured services.

- [GitHub authentication](docs/guide.md#github-authentication) · [Workspace roles](docs/guide.md#roles) · [Repository intelligence](docs/guide.md#repository-intelligence)
- [Connect signals](docs/guide.md#signals-and-connectors) · [Configure investigations](docs/guide.md#ai-investigation) · [Incident memory](docs/guide.md#persistent-incident-memory)
- [Local development](docs/guide.md#local-development) · [Verification](docs/guide.md#verification) · [PostgreSQL integration tests](docs/guide.md#postgresql-integration-tests)
