import type { View } from "./investigation.ts";

export function issueDraft(run: View["history"][number], repo: string) {
  const r = run.report;
  if (!r) return null;
  const lines = [
    "## Observations",
    ...r.evidence.map((s) => "- " + s),
    "",
    "## Hypothesis (" + r.confidence + " confidence)",
    r.hypothesis,
    "",
    "## Suggested reproduction (untested)",
    ...(r.steps.length
      ? r.steps.map((s, i) => i + 1 + ". " + s)
      : ["Insufficient evidence to suggest steps."]),
    "",
    "## Suggested fix",
    r.fix,
    "",
    "## Source revision",
    repo + " @ " + run.commit_sha,
    ...r.references.map(
      (ref) =>
        "- https://github.com/" +
        repo +
        "/blob/" +
        run.commit_sha +
        "/" +
        ref.path.split("/").map(encodeURIComponent).join("/") +
        "#L" +
        ref.line,
    ),
  ];
  return {
    title: Array.from((r.evidence[0] || r.hypothesis).replace(/\s+/g, " ").trim())
      .slice(0, 120)
      .join(""),
    body: lines.join("\n"),
  };
}
