import type { View } from "./investigation.ts";

// Report text comes from a model that read untrusted signal titles. Outside code
// spans, keep it from notifying people or loading remote images once published.
function inert(text: string) {
  return text
    .split("`")
    .map((part, i) =>
      i % 2
        ? part
        : part
            .replace(/(^|[^\w/.])@(?=[A-Za-z0-9])/g, "$1@\u200b")
            .replace(/!\[/g, "[")
            .replace(/<(?=\/?[A-Za-z!])/g, "&lt;"),
    )
    .join("`");
}
const line = (text: string) => inert(text.replace(/\s+/g, " ").trim());

export function issueDraft(run: View["history"][number], repo: string) {
  const r = run.report;
  if (!r) return null;
  const lines = [
    "## Observations",
    ...r.evidence.map(
      (s, i) =>
        (r.references.some((ref) => ref.observation !== undefined) ? i + 1 + ". " : "- ") + line(s),
    ),
    "",
    "## Hypothesis (" + r.confidence + " confidence)",
    inert(r.hypothesis),
    "",
    "## Suggested reproduction (untested)",
    ...(r.steps.length
      ? r.steps.map((s, i) => i + 1 + ". " + line(s))
      : ["Insufficient evidence to suggest steps."]),
    "",
    "## Suggested fix",
    inert(r.fix),
    "",
    "## Source revision",
    repo + " @ " + run.commit_sha,
    ...r.references.map(
      (ref) =>
        (ref.observation ? "- Observation " + ref.observation + " · " : "- ") +
        "https://github.com/" +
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
    title:
      (r.title && line(r.title)) ||
      Array.from(line(r.evidence[0] || r.hypothesis))
        .slice(0, 120)
        .join("")
        .trim(),
    body: lines.join("\n"),
  };
}
