# How SignalOps investigates an incident

[Download diagram](architecture.png) · [Overview](../README.md) · [Operator guide](guide.md) · [Demo script](demo-script.md)

The Go API owns authorization, job admission and report validation. Each Sprite has a specific job. The diagram follows a live investigation after repository analysis. Dotted lines mark optional evidence paths.

```mermaid
%% Keep labels short and explicitly wrapped: GitHub's Mermaid renderer can
%% clip long, single-line text inside its fixed-size SVG node boxes.
flowchart TD
    Alerts["Webhooks<br/>and signals"] --> API
    UI["Engineer UI<br/>React and Effect"] --> API["Go API<br/>authorization"]
    API --> DB[("PostgreSQL<br/>incidents and jobs")]
    DB --> Worker["Worker<br/>access and budget"]
    Worker -->|Pinned snapshot| GitHub["GitHub App"]
    Worker -.-> MCP["MCP Sprite<br/>read only"]
    Worker -.-> Search["Search Sprite<br/>query"]
    Worker -.-> Recall["Memory Sprite<br/>titles"]
    Search -.-> Exa["Fly connector<br/>Exa"]
    Recall -.-> Pinecone["Fly connector<br/>Pinecone"]
    GitHub --> Context["Bounded evidence<br/>selection"]
    MCP -.-> Context
    Exa -.-> Context
    Pinecone -.-> Context
    Context --> Agent["Claude Code<br/>on a Sprite"]
    Agent --> Validate["Go worker<br/>check citations<br/>and access"]
    Validate --> Reports[("PostgreSQL<br/>timeline and report")]
    Reports -->|Authorized API read| Review["Engineer reviews<br/>report and draft"]
    Review -->|Explicit approval via API| Issue["GitHub or Linear<br/>issue"]
    classDef sprite fill:#133b32,color:#fff,stroke:#468774
    class MCP,Search,Recall,Agent sprite
```

**Reading the diagram.** Solid arrows trace the incident through the worker to a report. Both database symbols refer to the same PostgreSQL instance. The green boxes are separate Sprite jobs. Connector results return through their respective Sprites. A report can end at review without creating an issue.

## What crosses each boundary

| Job                 | Input                                                                                   | Result and limits                                                                                                                                                                                     |
| ------------------- | --------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Repository analysis | A pinned archive for the authorized repository                                          | A separate Sprite reads selected files without executing the repository. PostgreSQL keeps the summary and its revision.                                                                               |
| Managed MCP         | Approved server, saved tool arguments and connector configuration                       | One scoped tool call at most. The worker filters observations by service, environment and time. Use a trusted server with read-only credentials because annotations alone cannot enforce permissions. |
| Exa via Fly         | A fixed public query                                                                    | Background links. The search Sprite receives no repository code or incident payload.                                                                                                                  |
| Pinecone via Fly    | Current and candidate incident titles, plus ranking options                             | Ranks earlier reports. PostgreSQL holds the reports. A gateway failure falls back to local matching. Titles can be sensitive.                                                                         |
| Diagnosis           | Selected source excerpts, incident context, optional evidence and the Claude credential | Claude Code runs with tools disabled. A cited line must exist in the supplied excerpt. A cited signal must have been supplied. Neither check establishes causality.                                   |

Fly holds the provider keys for the Exa and Pinecone gateway paths. Each uses a dedicated Sprite prefix. Direct Pinecone access and managed MCP have their own credentials and do not demonstrate use of a Fly connector.

## Failure and recovery

- **Before admission**, missing permissions or an exhausted daily budget can prevent a run. Existing reports remain subject to access checks.
- **During collection**, an unavailable optional source can leave less context. Check the timeline and the supplied evidence before relying on a conclusion.
- **During diagnosis**, timeout or invalid output can fail the run. The previous completed report retains its own timestamp and revision. Opening it costs no new run. A retry consumes budget.
- **At handoff**, the reviewer checks the proposed text and destination before publishing. The worker never publishes autonomously.

## Verification paths

The [rehearsal](guide.md#rehearse-without-credentials) replaces all network APIs with fixtures. The [database tests](guide.md#postgresql-integration-tests) exercise the Go worker with simulated providers. For live acceptance, use the [connector checklist](submission.md#live-evidence-checklist).

Read the implementation in the [worker](../apps/api/internal/workspace/investigation_worker.go), [MCP selection](../apps/api/internal/workspace/investigation_mcp.go), [prompt and validation code](../apps/api/internal/workspace/diagnosis.go) and [report panel](../apps/web/src/investigation-panel.tsx).
