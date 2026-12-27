import { useEffect } from "react";
import { useAtomRefresh, useAtomSet, useAtomValue } from "@effect/atom-react";
import { investigationsFor, investigateFor } from "./atoms.ts";
import { runState, settingsInput, type View } from "./investigation.ts";
import { resultProblem } from "./auth-messages.ts";
import { field, formatTime, muted, ProblemNote } from "./ui.tsx";

const failures: Record<string, string> = {
  interrupted: "The worker was interrupted or the job expired.",
  timeout: "Time limit reached. Increase the timeout or reduce context.",
  settings_changed: "Settings changed. Review them before retrying.",
  access_revoked: "Workspace or repository access changed.",
  github_access: "Could not confirm GitHub access.",
  snapshot_failed: "Could not read the pinned source archive.",
  context_limit: "Increase the context limit or shorten the instructions.",
  invalid_report: "The response had an invalid format or unsupported source reference.",
  agent_failed: "The Sprite or Claude command failed.",
  save_failed: "Could not save the report. Check your permissions.",
};

function Report({ run, repo, head }: { run: View["history"][number]; repo: string; head: string }) {
  const report = run.report;
  return (
    <div className="space-y-3 break-words">
      <p className={muted}>
        Source {run.commit_sha.slice(0, 8)} · Memory {run.memory_sha.slice(0, 8)}
      </p>
      {run.commit_sha !== run.memory_sha ? <p>Memory is from a different revision.</p> : null}
      {run.commit_sha !== head ? <p>The repository has changed since this run.</p> : null}
      {run.failure ? <p role="alert">{failures[run.failure] ?? "Investigation failed."}</p> : null}
      {report ? (
        <>
          <h5 className="font-semibold">Reported observations</h5>
          <ul className="list-disc pl-5">
            {report.evidence.map((fact, i) => (
              <li key={i}>{fact}</li>
            ))}
          </ul>
          <h5 className="font-semibold">Hypothesis · {report.confidence} confidence</h5>
          <p>{report.hypothesis}</p>
          {report.references.length ? (
            <ul>
              {report.references.map((ref, i) => (
                <li key={i}>
                  <a
                    className="underline"
                    target="_blank"
                    rel="noreferrer"
                    href={
                      "https://github.com/" +
                      repo +
                      "/blob/" +
                      run.commit_sha +
                      "/" +
                      ref.path.split("/").map(encodeURIComponent).join("/") +
                      "#L" +
                      ref.line
                    }
                  >
                    {ref.path}:{ref.line}
                  </a>
                </li>
              ))}
            </ul>
          ) : (
            <p className={muted}>No source lines cited.</p>
          )}
          <h5 className="font-semibold">Suggested reproduction steps · untested</h5>
          {report.steps.length ? (
            <ol className="list-decimal pl-5">
              {report.steps.map((step, i) => (
                <li key={i}>{step}</li>
              ))}
            </ol>
          ) : (
            <p>Insufficient evidence to suggest steps.</p>
          )}
          <h5 className="font-semibold">Suggested fix</h5>
          <p>{report.fix}</p>
        </>
      ) : null}
    </div>
  );
}

export function InvestigationPanel({ scope, repo }: { scope: string; repo: string }) {
  const view = useAtomValue(investigationsFor(scope));
  const refresh = useAtomRefresh(investigationsFor(scope));
  const action = useAtomSet(investigateFor(scope));
  const result = useAtomValue(investigateFor(scope));
  const problem = resultProblem(view) ?? resultProblem(result);
  const data = view._tag === "Success" ? view.value : null;
  const state = data ? runState(data) : null;
  useEffect(() => {
    if (!state?.pending || view.waiting) return;
    const timer = window.setTimeout(refresh, 6000);
    return () => window.clearTimeout(timer);
  }, [state?.pending, view, refresh]);
  const p = data?.settings;
  const busy = view.waiting || result.waiting;
  return (
    <section
      aria-label="AI investigation"
      className="space-y-4 rounded-lg border border-emerald-950/20 bg-white/50 p-4"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h4 className="font-semibold">AI investigation · {repo}</h4>
        <button type="button" className="underline" disabled={busy} onClick={refresh}>
          Refresh history
        </button>
      </div>
      {problem ? <ProblemNote problem={problem} /> : null}
      {!data && view.waiting ? <p role="status">Checking GitHub access…</p> : null}
      {data && p && state ? (
        <>
          <p className={muted}>
            Uses saved repository analysis, nearby signals and bounded source excerpts from this
            repository. Claude receives this context through a disposable Sprite. Review all
            suggestions before acting.
          </p>
          <details open={!p.enabled} className="rounded border border-emerald-950/20 p-3">
            <summary className="cursor-pointer font-medium">Investigation settings</summary>
            <form
              key={JSON.stringify(p)}
              className="grid gap-3 pt-4"
              onSubmit={(e) => {
                e.preventDefault();
                action({ method: "PUT", body: settingsInput(new FormData(e.currentTarget)) });
              }}
            >
              <label>
                <input type="checkbox" name="enabled" defaultChecked={p.enabled} /> Enable AI for{" "}
                {repo}
              </label>
              <div className="grid gap-3 sm:grid-cols-2">
                <label className="grid gap-1">
                  Model
                  <select name="model" className={field} defaultValue={p.model}>
                    {["haiku", "sonnet", "opus"].map((m) => (
                      <option key={m} value={m}>
                        {m}
                      </option>
                    ))}
                  </select>
                </label>
                <label className="grid gap-1">
                  Workspace runs per UTC day
                  <input
                    className={field}
                    name="daily"
                    required
                    type="number"
                    min={1}
                    max={100}
                    defaultValue={p.daily}
                  />
                </label>
                <label className="grid gap-1">
                  Timeout (seconds)
                  <input
                    className={field}
                    name="timeout"
                    required
                    type="number"
                    min={30}
                    max={600}
                    defaultValue={p.timeout}
                  />
                </label>
                <label className="grid gap-1">
                  Prompt limit (KiB)
                  <input
                    className={field}
                    name="context_kib"
                    required
                    type="number"
                    min={16}
                    max={128}
                    defaultValue={p.context_kib}
                  />
                </label>
              </div>
              <label className="grid gap-1">
                Product context
                <textarea
                  className={field}
                  name="product"
                  maxLength={4000}
                  defaultValue={p.product}
                />
              </label>
              <label className="grid gap-1">
                Investigation instructions
                <textarea
                  className={field}
                  name="instructions"
                  maxLength={4000}
                  defaultValue={p.instructions}
                />
              </label>
              <p className={muted}>
                Shared with authorized repository managers. Omit secrets. Saving changes invalidates
                outstanding investigations for this repository.
              </p>
              <button className="button justify-self-start" disabled={busy}>
                Save investigation settings
              </button>
            </form>
          </details>
          <div className="flex flex-wrap items-center gap-3">
            <button
              type="button"
              className="button"
              disabled={busy || !!state.reason}
              onClick={() => action({ method: "POST" })}
            >
              {state.label}
            </button>
            <span className={muted}>
              {p.model} · {data.used} of {p.daily} workspace runs today
            </span>
          </div>
          {state.reason ? <p role="status">{state.reason}</p> : null}
          {data.history.length ? <h4 className="font-semibold">Your recent runs</h4> : null}
          {data.history.map((run, i) => (
            <details
              key={run.id}
              open={i === 0}
              className="space-y-3 border-t border-emerald-950/20 pt-3"
            >
              <summary className="cursor-pointer">
                {run.status} · {run.model} · {formatTime(run.created_at)}
              </summary>
              <Report run={run} repo={repo} head={data.head} />
            </details>
          ))}
        </>
      ) : null}
    </section>
  );
}
