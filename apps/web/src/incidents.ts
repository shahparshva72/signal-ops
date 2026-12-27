import { Schema } from "effect";
export const statuses = ["open", "investigating", "resolved", "dismissed"] as const;
const Policy = Schema.Struct({
  enabled: Schema.Boolean,
  minutes: Schema.Number,
  threshold: Schema.Number,
  reopen: Schema.Boolean,
  cross_environment: Schema.Boolean,
  cross_repository: Schema.Boolean,
  ai_review: Schema.Boolean,
});
const optional = Schema.optional(Schema.String);
const Group = Schema.Struct({
  id: Schema.String,
  title: Schema.String,
  severity: Schema.String,
  kind: Schema.String,
  project: Schema.String,
  full_name: Schema.String,
  observed_at: Schema.String,
  occurrences: Schema.Number,
  match_reason: Schema.String,
  metadata: Schema.Struct({
    service: optional,
    environment: optional,
    release: optional,
    trace_id: optional,
    error_type: optional,
    endpoint: optional,
    attributes: Schema.optional(Schema.Record(Schema.String, Schema.String)),
  }),
});
export const Incidents = Schema.Struct({
  policy: Policy,
  items: Schema.Array(
    Schema.Struct({
      id: Schema.String,
      status: Schema.Literals(statuses),
      severity: Schema.String,
      sources: Schema.Number,
      groups: Schema.Number,
      deliveries: Schema.Number,
      latest: Schema.String,
      timeline: Schema.Array(Group),
    }),
  ),
});
export type Board = typeof Incidents.Type;
export function policyInput(data: FormData): Board["policy"] {
  return {
    enabled: data.has("enabled"),
    minutes: Number(data.get("minutes")),
    threshold: Number(data.get("threshold")),
    reopen: data.has("reopen"),
    cross_environment: data.has("cross_environment"),
    cross_repository: data.has("cross_repository"),
    ai_review: data.has("ai_review"),
  };
}
export function incidentScope(ws: string, item: string, signal: string, user: string) {
  return (
    "/api/workspaces/" +
    encodeURIComponent(ws) +
    "/signals/" +
    encodeURIComponent(signal) +
    "/investigations?incident=" +
    encodeURIComponent(item) +
    "#" +
    user
  );
}
