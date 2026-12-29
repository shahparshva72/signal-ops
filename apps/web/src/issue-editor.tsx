import { useState } from "react";
import { useAtomSet, useAtomValue } from "@effect/atom-react";
import { publishIssueFor, releaseIssueFor } from "./atoms.ts";
import { issueDraft } from "./issue-draft.ts";
import type { View } from "./investigation.ts";
import { resultProblem } from "./auth-messages.ts";
import { checkboxLabel, fieldLabel, formHint, ProblemNote } from "./ui.tsx";
import { ConfirmAction, Disclosure } from "./workspace-ui.tsx";
import { Button } from "./components/ui/button.tsx";
import { Checkbox } from "./components/ui/checkbox.tsx";
import { Input } from "./components/ui/input.tsx";
import { NativeSelect } from "./components/ui/native-select.tsx";
import { Textarea } from "./components/ui/textarea.tsx";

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
    <Disclosure title="Review issue draft" className="rounded-xl">
      {issues.length ? (
        <ul
          className="grid gap-2 rounded-md border bg-muted/20 p-3 text-xs"
          aria-label="Existing publications"
        >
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
                  <ConfirmAction
                    trigger={
                      <Button
                        type="button"
                        variant="link"
                        size="sm"
                        className="h-auto px-0"
                        disabled={released.waiting}
                      >
                        I checked the tracker: no issue exists. Clear it
                      </Button>
                    }
                    title="Clear unconfirmed publication?"
                    description="Only clear this request after checking the tracker. If the issue was created there, another attempt makes a duplicate."
                    confirmLabel="Clear request"
                    busy={released.waiting}
                    onConfirm={() =>
                      release({
                        provider: issue.provider,
                        destination: issue.destination,
                        confirmed: true,
                      })
                    }
                  />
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
        className="grid gap-4 pt-3"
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
        <fieldset disabled={result.waiting} className="grid min-w-0 gap-4">
          <label className={fieldLabel}>
            Destination
            <NativeSelect value={provider} onChange={(e) => setProvider(e.target.value)}>
              <option value="github">GitHub · {repo}</option>
              <option value="linear">Linear</option>
            </NativeSelect>
          </label>
          {provider === "linear" ? (
            <>
              <label className={fieldLabel}>
                Linear team UUID
                <Input name="team" required />
              </label>
              <label className={fieldLabel}>
                Linear API key (used once)
                <Input name="key" type="password" autoComplete="one-time-code" required />
              </label>
            </>
          ) : null}
          <label className={fieldLabel}>
            Issue title
            <Input name="title" required maxLength={120} defaultValue={draft.title} />
          </label>
          <label className={fieldLabel}>
            Issue body (Markdown)
            <Textarea required name="body" rows={12} defaultValue={draft.body} />
          </label>
          <p className={formHint}>
            This sends the edited text to the selected destination, which may be public. Check
            source links, mentions and sensitive data. Mentions, images and HTML from the report are
            made inert in the draft. Unsaved edits are lost on reload. Existing SignalOps
            publications for this destination are reused.
          </p>
          <label className={checkboxLabel} key={provider}>
            <Checkbox className="mt-0.5" required name="approved" /> I reviewed the text and approve
            publication to {provider === "github" ? repo : "this Linear team"}.
          </label>
          <Button className="justify-self-start">
            {result.waiting ? "Publishing…" : "Publish issue"}
          </Button>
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
    </Disclosure>
  );
}
