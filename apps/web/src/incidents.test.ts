import assert from "node:assert/strict";
import { test } from "node:test";
import { Schema } from "effect";
import { incidentScope, Incidents, policyInput } from "./incidents.ts";
import { incidentBoardFor } from "./atoms.ts";

test("correlation settings send explicit booleans, including disabled options", () => {
  const data = new FormData();
  data.set("minutes", "30");
  data.set("threshold", "75");
  data.set("enabled", "on");
  data.set("reopen", "on");
  const policy = policyInput(data);
  assert.deepEqual(policy, {
    minutes: 30,
    threshold: 75,
    enabled: true,
    reopen: true,
    cross_environment: false,
    cross_repository: false,
    ai_review: false,
  });
  const decode = Schema.decodeUnknownSync(Incidents);
  assert.deepEqual(decode({ policy, items: [] }), { policy, items: [] });
  assert.throws(() => decode({ policy, items: [{ status: "unknown" }] }));
});

test("incident queries isolate workspace, group and requester", () => {
  assert.notEqual(incidentBoardFor("one"), incidentBoardFor("two"));
  const key = incidentScope("one", "group", "signal", "alice");
  assert.equal(key, "/api/workspaces/one/signals/signal/investigations?incident=group#alice");
  assert.notEqual(key, incidentScope("one", "other", "signal", "alice"));
  assert.notEqual(key, incidentScope("one", "group", "signal", "bob"));
});
