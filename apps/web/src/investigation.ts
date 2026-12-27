import { Schema } from "effect";

const Report = Schema.Struct({
  evidence: Schema.Array(Schema.String),
  hypothesis: Schema.String,
  confidence: Schema.Literals(["low", "medium", "high"]),
  steps: Schema.Array(Schema.String),
  fix: Schema.String,
  references: Schema.Array(Schema.Struct({ path: Schema.String, line: Schema.Number })),
});
export const InvestigationView = Schema.Struct({
  available: Schema.Boolean,
  used: Schema.Number,
  head: Schema.String,
  settings: Schema.Struct({
    enabled: Schema.Boolean,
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
      created_at: Schema.String,
      model: Schema.String,
      commit_sha: Schema.String,
      memory_sha: Schema.String,
      status: Schema.Literals(["queued", "running", "failed", "completed"]),
      failure: Schema.NullOr(Schema.String),
      report: Schema.NullOr(Report),
    }),
  ),
});
export type View = typeof InvestigationView.Type;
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
    enabled: form.has("enabled"),
    model: form.get("model"),
    daily: Number(form.get("daily")),
    timeout: Number(form.get("timeout")),
    context_kib: Number(form.get("context_kib")),
    product: form.get("product"),
    instructions: form.get("instructions"),
  };
}
