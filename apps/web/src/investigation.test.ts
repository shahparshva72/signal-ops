import { test } from "node:test";
import assert from "node:assert/strict";
import { Schema } from "effect";
import {
  failures,
  monitoringStatus,
  memoryInput,
  InvestigationView,
  runState,
  settingsInput,
  type View,
} from "./investigation.ts";
import { investigationsFor } from "./atoms.ts";

const settings = {
  enabled: true,
  exa_gateway: "",
  exa_query: "",
  watch: "critical",
  model: "haiku",
  daily: 5,
  timeout: 90,
  context_kib: 64,
  product: "Parcel tracker",
  instructions: "Prioritize checkout",
} as const;
const view: View = {
  settings,
  monitoring: null,
  exa_prefix: "so-exa-test-",
  available: true,
  head: "abc",
  used: 0,
  history: [],
  issues: [],
};
const run = {
  id: "1",
  automatic: false,
  model: "haiku",
  created_at: "2026-01-01",
  commit_sha: "abc",
  memory_sha: "def",
  report: null,
  failure: null,
};

test("investigation settings serialize numeric limits and explicit opt-in", () => {
  const form = new FormData();
  for (const [k, v] of Object.entries(settings)) form.set(k, String(v));
  assert.deepEqual(settingsInput(form), { ...settings, gather: false, mcp_seconds: 0 });
  form.set("gather", "on");
  assert.equal(settingsInput(form).gather, true);
  form.set("watch", "error");
  assert.equal(settingsInput(form).watch, "error");
  form.delete("enabled");
  assert.equal(settingsInput(form).watch, "");
  assert.equal(settingsInput(form).enabled, false);
});

test("investigation action respects worker, opt-in, budget and pending jobs", () => {
  assert.equal(runState(view).reason, null);
  assert.ok(runState({ ...view, available: false }).reason);
  assert.ok(runState({ ...view, settings: { ...settings, enabled: false } }).reason);
  assert.ok(runState({ ...view, used: 5 }).reason);
  for (const status of ["queued", "running"] as const) {
    const s = runState({ ...view, history: [{ ...run, status }] });
    assert.ok(s.pending && s.reason);
  }
  const retry = runState({ ...view, history: [{ ...run, status: "failed", failure: "timeout" }] });
  assert.equal(retry.label, "Retry investigation");
  assert.equal(retry.reason, null);
});

test("private investigation atoms isolate requester and workspace", () => {
  const a = investigationsFor("/workspaces/a/signals/1/investigations#alice");
  assert.notEqual(a, investigationsFor("/workspaces/a/signals/1/investigations#bob"));
  assert.notEqual(a, investigationsFor("/workspaces/b/signals/1/investigations#alice"));
});

test("report decoder rejects an invalid diagnosis", () => {
  const decode = Schema.decodeUnknownSync(InvestigationView);
  assert.deepEqual(decode(view), view);
  assert.throws(() =>
    decode({ ...view, history: [{ ...run, status: "completed", report: { confidence: 99 } }] }),
  );
});

test("every stored failure code tells the user what to do next", () => {
  // Keep in step with the codes written by investigation_worker.go and diagnosis.go.
  const stored = [
    "interrupted",
    "timeout",
    "settings_changed",
    "access_revoked",
    "github_access",
    "snapshot_failed",
    "context_limit",
    "invalid_report",
    "agent_failed",
    "save_failed",
    "claude_auth",
    "claude_limit",
    "claude_unavailable",
    "claude_failed",
  ];
  for (const code of stored) {
    assert.ok(failures[code] && failures[code].length > 20, code);
    assert.doesNotMatch(failures[code]!, /undefined|null/);
  }
  assert.match(failures.claude_auth!, /setup-token/);
  assert.match(failures.claude_limit!, /limit/i);
});

test("monitoring distinguishes unavailable, delayed, waiting and budget states", () => {
  const monitoring = { owner: "owner", since: "2026-12-01", last_scan: null, stale: false };
  const active = { ...view, monitoring };
  assert.equal(monitoringStatus(view), "Monitoring off");
  assert.equal(monitoringStatus(active), "Waiting for first scan");
  assert.equal(monitoringStatus({ ...active, available: false }), "Worker unavailable");
  assert.equal(monitoringStatus({ ...active, used: settings.daily }), "Daily budget reached");
  assert.equal(
    monitoringStatus({ ...active, monitoring: { ...monitoring, stale: true } }),
    "Scan overdue",
  );
  assert.equal(
    monitoringStatus({ ...active, monitoring: { ...monitoring, last_scan: "2026-12-02" } }),
    "Scanning",
  );
});

test("Exa settings accept the Fly search URL and send only the approved query", () => {
  const form = new FormData();
  form.set("exa_gateway", "http://sprite.internal/v1/gateway/exa/conn_demo/search");
  form.set("exa_query", " public docs ");
  assert.equal(settingsInput(form).exa_gateway, "http://sprite.internal/v1/gateway/exa/conn_demo");
  assert.equal(settingsInput(form).exa_query, "public docs");
});

test("memory provider opt-in never sends a stale Pinecone key to local mode", () => {
  const f = new FormData();
  f.set("key", "test-key");
  assert.deepEqual(memoryInput(f), { recall: { mode: "off" } });
  f.set("mode", "pinecone");
  assert.deepEqual(memoryInput(f), { recall: { mode: "pinecone", key: "test-key" } });
  f.set("mode", "sprites");
  f.set("gateway", "http://sprite.internal/v1/gateway/pinecone/conn_test/rerank");
  assert.deepEqual(memoryInput(f), {
    recall: { mode: "sprites", gateway: "http://sprite.internal/v1/gateway/pinecone/conn_test" },
  });
  f.set("mode", "local");
  assert.deepEqual(memoryInput(f), { recall: { mode: "local" } });
});
