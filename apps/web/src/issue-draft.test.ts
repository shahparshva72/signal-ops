import { test } from "node:test";
import assert from "node:assert/strict";
import { issueDraft } from "./issue-draft.ts";
import type { View } from "./investigation.ts";
const run: View["history"][number] = {
  id: "run",
  status: "completed",
  model: "haiku",
  commit_sha: "abc",
  memory_sha: "def",
  failure: null,
  created_at: "2026-01-01",
  report: {
    evidence: ["Timeout\non payment"],
    confidence: "low",
    steps: ["Open checkout"],
    hypothesis: "Expired discount",
    fix: "Check expiry",
    references: [{ path: "web/a b.ts", line: 9 }],
  },
};
test("issue drafts separate hypotheses, untested steps and pinned links", () => {
  const draft = issueDraft(run, "org/service");
  assert.equal(draft?.title, "Timeout on payment");
  assert.ok(draft?.body.includes("Hypothesis (low confidence)"));
  assert.ok(draft?.body.includes("untested"));
  assert.ok(draft?.body.includes("/org/service/blob/abc/web/a%20b.ts#L9"));
  assert.equal(issueDraft({ ...run, report: null }, "org/service"), null);
});
