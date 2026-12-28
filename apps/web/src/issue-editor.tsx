import { useState } from "react";
import { useAtomSet, useAtomValue } from "@effect/atom-react";
import { publishIssueFor, releaseIssueFor } from "./atoms.ts";
import { issueDraft } from "./issue-draft.ts";
import type { View } from "./investigation.ts";
import { resultProblem } from "./auth-messages.ts";
import { field, muted, ProblemNote } from "./ui.tsx";

export function IssueEditor({
  scope,
  repo,
  run,
  issues,
}: {
  scope: string;
  repo: string;
  run: View["history"][number];
  issues: View["issues"];
}) {
  const draft = issueDraft(run, repo);
  const [provider, setProvider] = useState("github");
  const atom = publishIssueFor(scope + "#" + run.id + "#" + provider);
  const send = useAtomSet(atom);
  const result = useAtomValue(atom);
  const release = useAtomSet(releaseIssueFor(scope + "#" + run.id));
  const released = useAtomValue(releaseIssueFor(scope + "#" + run.id));
  const problem = resultProblem(result);
  const releaseProblem = resultProblem(released);
  if (!draft) return null;
  return (
    <details className="rounded border border-emerald-950/20 p-3">
      <summary className="cursor-pointer font-medium">Review issue draft</summary>
      {issues.length ? (
        <ul className="grid gap-1 pt-3" aria-label="Existing publications">
          {issues.map((issue) => (
            <li key={issue.provider + issue.destination} className="break-all">
              {issue.provider === "github" ? "GitHub" : "Linear"} · {issue.destination} ·{" "}
              {issue.url ? (
                <a className="underline" href={issue.url} target="_blank" rel="noreferrer">
                  {issue.url}
                </a>
              ) : issue.pending ? (
                <>
                  unconfirmed request.{" "}
                  <button
                    type="button"
                    className="underline"
                    disabled={released.waiting}
                    onClick={() => {
                      if (
                        window.confirm(
                          "Clear this request only after checking the tracker. If the issue was created there, another attempt makes a duplicate.",
                        )
                      )
                        release({
                          provider: issue.provider,
                          destination: issue.destination,
                          confirmed: true,
                        });
                    }}
                  >
                    I checked the tracker: no issue exists. Clear it
                  </button>
                </>
              ) : (
                "published by another manager"
              )}
            </li>
          ))}
        </ul>
      ) : null}
      {releaseProblem ? <ProblemNote problem={releaseProblem} /> : null}
      <form
        className="grid gap-3 pt-3"
        onInput={(e) => {
          const approval = e.currentTarget.elements.namedItem("approved") as HTMLInputElement;
          if (e.target !== approval) approval.checked = false;
        }}
        onSubmit={(e) => {
          e.preventDefault();
          const data = new FormData(e.currentTarget);
          const key = e.currentTarget.elements.namedItem("key") as HTMLInputElement | null;
          if (key) key.value = "";
          send({
            provider,
            title: data.get("title"),
            body: data.get("body"),
            approved: data.has("approved"),
            destination: provider === "github" ? repo : data.get("team"),
            key: data.get("key") ?? "",
          });
        }}
      >
        <fieldset disabled={result.waiting} className="grid min-w-0 gap-3">
          <label className="grid gap-1">
            Destination
            <select
              className={field}
              value={provider}
              onChange={(e) => setProvider(e.target.value)}
            >
              <option value="github">GitHub · {repo}</option>
              <option value="linear">Linear</option>
            </select>
          </label>
          {provider === "linear" ? (
            <>
              <label className="grid gap-1">
                Linear team UUID
                <input name="team" required className={field} />
              </label>
              <label className="grid gap-1">
                Linear API key (used once)
                <input
                  name="key"
                  type="password"
                  autoComplete="one-time-code"
                  required
                  className={field}
                />
              </label>
            </>
          ) : null}
          <label className="grid gap-1">
            Issue title
            <input
              className={field}
              name="title"
              required
              maxLength={120}
              defaultValue={draft.title}
            />
          </label>
          <label className="grid gap-1">
            Issue body (Markdown)
            <textarea required name="body" className={field} rows={12} defaultValue={draft.body} />
          </label>
          <p className={muted}>
            This sends the edited text to the selected destination, which may be public. Check
            source links, mentions and sensitive data. Mentions, images and HTML from the report are
            made inert in the draft. Unsaved edits are lost on reload. Existing SignalOps
            publications for this destination are reused.
          </p>
          <label key={provider}>
            <input type="checkbox" required name="approved" /> I reviewed the text and approve
            publication to {provider === "github" ? repo : "this Linear team"}.
          </label>
          <button className="button justify-self-start">
            {result.waiting ? "Publishing…" : "Publish issue"}
          </button>
        </fieldset>
        {problem ? <ProblemNote problem={problem} /> : null}
        {result._tag === "Success" && !result.waiting ? (
          <a
            className="underline break-all"
            href={result.value.url}
            target="_blank"
            rel="noreferrer"
          >
            View published issue · {result.value.url}
          </a>
        ) : null}
      </form>
    </details>
  );
}
