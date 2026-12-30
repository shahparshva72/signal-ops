import { Schema } from "effect";

const Report = Schema.Struct({
  gather: Schema.optional(
    Schema.Struct({
      found: Schema.Number,
      supplied: Schema.Array(
        Schema.Struct({
          id: Schema.String,
          provider: Schema.String,
          title: Schema.String,
          observed_at: Schema.String,
          reason: Schema.String,
        }),
      ),
    }),
  ),
  recall: Schema.optional(
    Schema.Struct({
      mode: Schema.Literals(["local", "sprites", "pinecone", "fallback", "unavailable"]),
      sources: Schema.Array(
        Schema.Struct({ id: Schema.String, title: Schema.String, commit: Schema.String }),
      ),
    }),
  ),
  exa_omitted: Schema.optional(Schema.Boolean),
  exa: Schema.optional(
    Schema.NullOr(Schema.Array(Schema.Struct({ title: Schema.String, url: Schema.String }))),
  ),
  evidence: Schema.Array(Schema.String),
  title: Schema.optional(Schema.String),
  hypothesis: Schema.String,
  confidence: Schema.Literals(["low", "medium", "high"]),
  steps: Schema.Array(Schema.String),
  fix: Schema.String,
  signal_citations: Schema.optional(
    Schema.Array(Schema.Struct({ observation: Schema.Number, id: Schema.String })),
  ),
  references: Schema.Array(
    Schema.Struct({
      observation: Schema.optional(Schema.Number),
      path: Schema.String,
      line: Schema.Number,
    }),
  ),
});
export const InvestigationView = Schema.Struct({
  available: Schema.Boolean,
  recall: Schema.optional(Schema.Literals(["off", "local", "sprites", "pinecone"])),
  exa_prefix: Schema.String,
  pinecone_prefix: Schema.optional(Schema.String),
  monitoring: Schema.NullOr(
    Schema.Struct({
      owner: Schema.String,
      since: Schema.String,
      last_scan: Schema.NullOr(Schema.String),
      stale: Schema.Boolean,
    }),
  ),
  used: Schema.Number,
  head: Schema.String,
  settings: Schema.Struct({
    enabled: Schema.Boolean,
    mcp_seconds: Schema.optional(Schema.Number),
    gather: Schema.optional(Schema.Boolean),
    exa_gateway: Schema.String,
    exa_query: Schema.String,
    linear_all: Schema.optional(Schema.Boolean),
    linear_team: Schema.optional(Schema.String),
    watch: Schema.Literals(["", "critical", "error"]),
    model: Schema.Literals(["haiku", "sonnet", "opus"]),
    timeout: Schema.Number,
    context_kib: Schema.Number,
    daily: Schema.Number,
    product: Schema.String,
    instructions: Schema.String,
  }),
  history: Schema.Array(
    Schema.Struct({
      id: Schema.String,
      automatic: Schema.Boolean,
      created_at: Schema.String,
      timeline: Schema.optional(
        Schema.Array(
          Schema.Struct({ at: Schema.String, stage: Schema.String, detail: Schema.String }),
        ),
      ),
      started_at: Schema.optional(Schema.NullOr(Schema.String)),
      finished_at: Schema.optional(Schema.NullOr(Schema.String)),
      model: Schema.String,
      commit_sha: Schema.String,
      memory_sha: Schema.String,
      status: Schema.Literals(["queued", "running", "failed", "completed"]),
      failure: Schema.NullOr(Schema.String),
      report: Schema.NullOr(Report),
    }),
  ),
  // What already went out for this signal or incident. Only the publisher sees the link.
  issues: Schema.Array(
    Schema.Struct({
      provider: Schema.String,
      destination: Schema.String,
      url: Schema.NullOr(Schema.String),
      pending: Schema.Boolean,
    }),
  ),
});
export type View = typeof InvestigationView.Type;
/** Every failure code the worker can store, with what the user can do about it. */
export const failures: Record<string, string> = {
  interrupted: "The worker was interrupted or the job expired.",
  timeout: "Time limit reached. Increase the timeout or reduce context.",
  settings_changed: "Settings changed. Review them before retrying.",
  access_revoked: "Workspace or repository access changed.",
  github_access: "Could not confirm GitHub access.",
  snapshot_failed: "Could not read the pinned source archive.",
  context_limit: "Increase the context limit or shorten the instructions.",
  invalid_report: "The response had an invalid format or unsupported source reference.",
  agent_failed: "The Sprite could not be created or did not respond. Retry shortly.",
  claude_auth:
    "Claude rejected the server's subscription token. Run claude setup-token and update CLAUDE_CODE_OAUTH_TOKEN.",
  claude_limit: "The Claude subscription usage limit was reached. Retry later.",
  claude_unavailable: "Claude Code is not installed on the Sprite image.",
  claude_failed: "Claude Code exited with an error. Retry, or try another model.",
  save_failed: "Could not save the report. Check your permissions.",
};

export function runState(view: View) {
  const last = view.history[0];
  const pending = last?.status === "queued" || last?.status === "running";
  const reason = !view.available
    ? "The server needs Sprites and Claude credentials."
    : !view.settings.enabled
      ? "Enable AI for this repository in settings."
      : pending
        ? "Investigation " + last.status + "…"
        : view.used >= view.settings.daily
          ? "Daily budget reached. Resets at midnight UTC."
          : null;
  return {
    pending,
    reason,
    label:
      last?.status === "failed"
        ? "Retry investigation"
        : last
          ? "Investigate again"
          : "Run investigation",
  };
}
export function settingsInput(form: FormData) {
  return {
    mcp_seconds: Number(form.get("mcp_seconds") ?? 0),
    gather: form.has("gather"),
    enabled: form.has("enabled"),
    exa_gateway: String(form.get("exa_gateway") ?? "")
      .trim()
      .replace(/\/search$|\/$/, ""),
    exa_query: String(form.get("exa_query") ?? "").trim(),
    ...(form.get("linear_team")
      ? {
          linear_all: form.has("linear_all"),
          linear_team: String(form.get("linear_team")).trim(),
          linear_key: String(form.get("linear_key") ?? "").trim(),
        }
      : {}),
    watch: form.has("enabled") ? String(form.get("watch") ?? "") : "",
    model: form.get("model"),
    daily: Number(form.get("daily")),
    timeout: Number(form.get("timeout")),
    context_kib: Number(form.get("context_kib")),
    product: form.get("product"),
    instructions: form.get("instructions"),
  };
}

export function monitoringStatus(view: View) {
  const m = view.monitoring;
  if (!m) return "Monitoring off";
  if (!view.available) return "Worker unavailable";
  if (m.stale) return "Scan overdue";
  if (view.used >= view.settings.daily) return "Daily budget reached";
  return m.last_scan ? "Scanning" : "Waiting for first scan";
}

export function memoryInput(form: FormData) {
  const mode = String(form.get("mode") ?? "off");
  return {
    recall: {
      mode,
      ...(mode === "sprites"
        ? {
            gateway: String(form.get("gateway") ?? "")
              .trim()
              .replace(/\/rerank$|\/$/, ""),
          }
        : {}),
      ...(mode === "pinecone" ? { key: String(form.get("key") ?? "").trim() } : {}),
    },
  };
}
