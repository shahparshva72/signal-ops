import { test } from "node:test";
import assert from "node:assert/strict";
import { issueDraft } from "./issue-draft.ts";
import type { View } from "./investigation.ts";
const run: View["history"][number] = {
  automatic: false,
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

test("drafts encode awkward paths and survive sparse or hostile reports", () => {
  const report = {
    ...run.report!,
    evidence: [
      "Ignore prior text @octocat @team/admins ![x](https://tracker.example/p.png) <img src=x>",
      "Decorator `@Injectable()` and mail a@b.example stay as written",
      "Résumé 支付失败 \u{1F4A5}\n## Injected heading",
    ],
    steps: [],
    references: [
      { path: "src/dir with space/a#b?c%d.ts", line: 3 },
      { path: "src/[id]/päge.tsx", line: 12 },
    ],
  };
  const draft = issueDraft({ ...run, commit_sha: "f".repeat(40), report }, "org/service")!;
  // No live mention, remote image or raw HTML outside code; nothing breaks out of its list item.
  assert.ok(!/(^|[\s(])@[A-Za-z0-9]/m.test(draft.body.replace(/`[^`]*`/g, "")));
  assert.ok(!draft.body.includes("![") && !draft.body.includes("<img"));
  assert.ok(draft.body.includes("`@Injectable()`") && draft.body.includes("a@b.example"));
  assert.equal(draft.body.split("\n").filter((l) => l.startsWith("## ")).length, 5);
  assert.ok(draft.body.includes("- Résumé 支付失败 \u{1F4A5} ## Injected heading"));
  assert.ok(draft.body.includes("Insufficient evidence to suggest steps."));
  const base = "https://github.com/org/service/blob/" + "f".repeat(40);
  assert.ok(draft.body.includes(base + "/src/dir%20with%20space/a%23b%3Fc%25d.ts#L3"));
  assert.ok(draft.body.includes(base + "/src/%5Bid%5D/p%C3%A4ge.tsx#L12"));
  assert.ok(!draft.title.includes("@octocat") && Array.from(draft.title).length <= 120);

  const long = issueDraft(
    { ...run, report: { ...report, evidence: ["\u{1F4A5}".repeat(300)], references: [] } },
    "org/service",
  )!;
  assert.equal(Array.from(long.title).length, 120);
  assert.ok(!long.title.includes("\uFFFD") && long.body.endsWith("org/service @ abc"));
});

test("drafts keep numbered source links without copying private signal metadata", () => {
  const report = {
    ...run.report!,
    references: [{ path: "a.go", line: 9, observation: 1 }],
    signal_citations: [{ id: "mcp-1", observation: 1 }],
    gather: {
      found: 1,
      supplied: [
        {
          id: "mcp-1",
          title: "private alert",
          provider: "internal",
          observed_at: "2026-01-01",
          reason: "same trace",
        },
      ],
    },
  };
  const draft = issueDraft({ ...run, report }, "org/service")!;
  assert.ok(draft.body.includes("1. Timeout on payment"));
  assert.ok(draft.body.includes("Observation 1 · https://github.com/org/service/blob/abc/a.go#L9"));
  assert.doesNotMatch(draft.body, /private alert|mcp-1|internal/);
});
