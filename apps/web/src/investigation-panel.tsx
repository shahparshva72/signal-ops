import { IssueEditor } from "./issue-editor.tsx";
import { useEffect, useRef, useState } from "react";
import { useAtomRefresh, useAtomSet, useAtomValue } from "@effect/atom-react";
import { investigationsFor, investigateFor } from "./atoms.ts";
import {
  failures,
  memoryInput,
  monitoringStatus,
  runState,
  settingsInput,
  type View,
} from "./investigation.ts";
import { resultProblem } from "./auth-messages.ts";
import { field, formatTime, muted, ProblemNote } from "./ui.tsx";

function Report({ run, repo, head }: { run: View["history"][number]; repo: string; head: string }) {
  const report = run.report;
  const sourceLink = (ref: NonNullable<typeof report>["references"][number]) => (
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
  );
  const unassigned = report?.references.filter((ref) => ref.observation === undefined) ?? [];
  return (
    <div className="space-y-3 break-words">
      <p className={muted}>
        Source {run.commit_sha.slice(0, 8)} · Memory {run.memory_sha.slice(0, 8)}
      </p>
      {run.commit_sha !== run.memory_sha ? <p>Memory is from a different revision.</p> : null}
      {run.commit_sha !== head ? <p>The repository has changed since this run.</p> : null}
      {run.failure ? <p role="alert">{failures[run.failure] ?? "Investigation failed."}</p> : null}
      {report && (
        <>
          <section className="space-y-2 rounded-md bg-emerald-950 p-4 text-white">
            <h5 className="text-xs font-semibold uppercase tracking-widest text-emerald-200">
              Hypothesis · {report.confidence} confidence
            </h5>
            <p className="text-lg leading-snug font-medium">{report.hypothesis}</p>
            <p className="text-sm text-emerald-100">
              Observations {report.evidence.length} · Code citations {report.references.length} ·
              Signals supplied {report.gather?.supplied.length ?? 0}
            </p>
          </section>
          <h5 className="font-semibold">Reported observations</h5>
          <ol className="space-y-3">
            {report.evidence.map((fact, i) => (
              <li key={i} className="grid grid-cols-[auto_1fr] gap-3">
                <span className="font-mono text-emerald-800">{String(i + 1).padStart(2, "0")}</span>
                <div className="min-w-0">
                  <p>{fact}</p>
                  <ul className="text-sm text-emerald-900">
                    {report.references
                      .filter((ref) => ref.observation === i + 1)
                      .map((ref, j) => (
                        <li key={j}>{sourceLink(ref)}</li>
                      ))}
                    {report.signal_citations
                      ?.filter((c) => c.observation === i + 1)
                      .map((c, j) => {
                        const item = report.gather?.supplied.find((m) => m.id === c.id);
                        return item ? (
                          <li key={j}>
                            <strong>{item.provider}</strong> · {item.title} ·{" "}
                            {formatTime(item.observed_at)}
                          </li>
                        ) : null;
                      })}
                  </ul>
                </div>
              </li>
            ))}
          </ol>
          {unassigned.length > 0 && (
            <>
              <h5 className="font-semibold">Report sources</h5>
              <ul>
                {unassigned.map((ref, i) => (
                  <li key={i}>{sourceLink(ref)}</li>
                ))}
              </ul>
            </>
          )}
          {!report.references.length && (
            <p className={muted}>No source lines cited. Check the pinned revision before acting.</p>
          )}
        </>
      )}
      {run.timeline || run.started_at ? (
        <section className="space-y-2">
          <h5 className="font-semibold">Investigation timeline</h5>
          <ol className="space-y-2 border-l border-emerald-800/30 pl-3 text-sm">
            <li>Queued · {formatTime(run.created_at)}</li>
            {run.started_at && <li>Started · {formatTime(run.started_at)}</li>}
            {run.timeline?.map((item) => (
              <li key={item.stage} className="break-words">
                <strong>{item.stage}</strong> · {item.detail}
                <div className={muted}>{formatTime(item.at)}</div>
              </li>
            ))}
            {run.finished_at && (
              <li>
                {run.status === "completed" ? "Completed" : "Failed"} ·{" "}
                {formatTime(run.finished_at)}
              </li>
            )}
          </ol>
        </section>
      ) : null}
      {report ? (
        <>
          {report.gather ? (
            <section className="space-y-2">
              <h5 className="font-semibold">Evidence from other sources</h5>
              <p className={muted}>
                {report.gather.found === 0
                  ? "No matching observations to supply."
                  : report.gather.supplied.length +
                    " of " +
                    report.gather.found +
                    " matches supplied to Claude."}
              </p>
              <ul className="space-y-2">
                {report.gather.supplied.map((item) => (
                  <li key={item.id} className="border-l-2 border-emerald-700 pl-3">
                    <p className="break-words">{item.title}</p>
                    <p className={muted}>
                      {item.reason} · {item.provider} · {formatTime(item.observed_at)}
                    </p>
                  </li>
                ))}
              </ul>
            </section>
          ) : null}
          {report.recall ? (
            <section>
              <h5 className="font-semibold">
                Incident memory ·{" "}
                {report.recall.mode === "unavailable"
                  ? "Lookup unavailable"
                  : report.recall.mode === "fallback"
                    ? "Local (Pinecone unavailable)"
                    : report.recall.mode === "local"
                      ? "Local"
                      : report.recall.mode === "sprites"
                        ? "Pinecone via Sprites"
                        : "Pinecone direct"}
              </h5>
              {report.recall.sources.length ? (
                <>
                  <p className={muted}>Earlier reports supplied as unverified context</p>
                  <ul>
                    {report.recall.sources.map((item) => (
                      <li key={item.id}>
                        {item.title} · {item.commit.slice(0, 8)}
                      </li>
                    ))}
                  </ul>
                </>
              ) : (
                <p>No earlier reports supplied.</p>
              )}
            </section>
          ) : null}
          {report.exa !== undefined ? (
            <section>
              <h5 className="font-semibold">Exa · external background</h5>
              {report.exa_omitted ? (
                <p>These results exceeded the context limit. Claude did not receive them.</p>
              ) : null}
              {report.exa?.length ? (
                <ul>
                  {report.exa.map((source, i) => (
                    <li key={i}>
                      <a className="underline" target="_blank" rel="noreferrer" href={source.url}>
                        {source.title} · {source.url}
                      </a>
                    </li>
                  ))}
                </ul>
              ) : (
                <p>
                  {report.exa === null
                    ? "Search unavailable. Check Fly connector access."
                    : "No usable search results."}
                </p>
              )}
            </section>
          ) : null}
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

function MemoryForm({
  prefix,
  saved,
  busy,
  save,
}: {
  prefix: string;
  saved: string;
  busy: boolean;
  save: (body: ReturnType<typeof memoryInput>) => void;
}) {
  const [mode, setMode] = useState(saved);
  return (
    <details className="rounded border border-emerald-950/20 p-3">
      <summary className="cursor-pointer font-medium">
        My incident memory ·{" "}
        {saved === "sprites"
          ? "Pinecone via Sprites"
          : saved === "pinecone"
            ? "Pinecone"
            : saved === "local"
              ? "Local"
              : "Off"}
      </summary>
      <form
        className="grid gap-3 pt-4"
        onSubmit={(e) => {
          e.preventDefault();
          save(memoryInput(new FormData(e.currentTarget)));
          e.currentTarget.reset();
        }}
      >
        <p className={muted}>
          Use up to three of your previous investigations for this repository in manual and
          automatic reports. Local matching runs on the server. Changing providers removes your
          saved Pinecone key.
        </p>
        <label className="grid gap-1">
          Previous reports
          <select
            className={field}
            name="mode"
            value={mode}
            onChange={(e) => setMode(e.target.value)}
          >
            <option value="off">Off</option>
            <option value="local">Local · shared title words</option>
            <option value="sprites">Pinecone via Fly Sprites</option>
            <option value="pinecone">Pinecone direct</option>
          </select>
        </label>
        {mode === "sprites" ? (
          <>
            <p className={muted}>
              In Fly → Sprites → Connectors, add Pinecone and grant only this personal Sprite name
              prefix. Keep the API key in Fly.
            </p>
            <code className="break-all">{prefix}</code>
            <label className="grid gap-1">
              Pinecone gateway URL
              <input
                type="url"
                name="gateway"
                required
                className={field}
                placeholder="http://sprite.internal/v1/gateway/pinecone/…"
              />
            </label>
            <p className={muted}>
              The current and up to 20 previous titles go to a dedicated Sprite and Pinecone. Titles
              may be sensitive. Charges may apply. If reranking is unavailable, matching runs
              locally.
            </p>
          </>
        ) : null}
        {mode === "pinecone" ? (
          <>
            <p className={muted}>
              Each eligible run sends the current title and up to 20 prior titles to Pinecone.
              Titles may contain sensitive data. Charges may apply. Local matching takes over if the
              request fails.
            </p>
            <label className="grid gap-1">
              Pinecone API key
              <input
                className={field}
                name="key"
                type="password"
                autoComplete="new-password"
                maxLength={512}
                required={saved !== "pinecone"}
                placeholder={saved === "pinecone" ? "Leave blank to keep your key" : ""}
              />
            </label>
          </>
        ) : null}
        <button disabled={busy} className="button justify-self-start">
          Save my memory preferences
        </button>
      </form>
    </details>
  );
}

export function InvestigationPanel({ scope, repo }: { scope: string; repo: string }) {
  const view = useAtomValue(investigationsFor(scope));
  const refresh = useAtomRefresh(investigationsFor(scope));
  const action = useAtomSet(investigateFor(scope));
  const result = useAtomValue(investigateFor(scope));
  const problem = resultProblem(view) ?? resultProblem(result);
  const data = view._tag === "Success" ? view.value : null;
  const previous = useRef<HTMLDetailsElement>(null);
  const fallback =
    data?.history[0]?.status === "failed"
      ? data.history.find((run) => run.status === "completed" && run.report)
      : undefined;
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
          {data.monitoring ? (
            <section
              aria-label="Monitoring status"
              className="space-y-1 rounded border border-emerald-950/20 p-3 text-sm break-words"
            >
              <h5 className="font-semibold">
                {monitoringStatus(data)} ·{" "}
                {p.watch === "critical" ? "Critical only" : "Errors and critical"}
              </h5>
              <p>
                Managed by @{data.monitoring.owner} since {formatTime(data.monitoring.since)}
              </p>
              <p className={muted}>
                Last scheduler scan ·{" "}
                {data.monitoring.last_scan
                  ? formatTime(data.monitoring.last_scan)
                  : "None since activation"}
              </p>
              <p className={muted}>
                Refresh history to update. A scan checks for eligible incidents and does not
                guarantee a report.
              </p>
            </section>
          ) : null}
          <MemoryForm
            prefix={data.pinecone_prefix ?? ""}
            key={scope + data.recall}
            saved={data.recall ?? "off"}
            busy={busy}
            save={(body) => action({ method: "PUT", body })}
          />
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
              <fieldset className="min-w-0 space-y-2 rounded border p-3">
                <legend>Signal evidence</legend>
                <label>
                  <input type="checkbox" name="gather" defaultChecked={p.gather} /> Gather evidence
                  from other sources
                </label>
                <p className={muted}>
                  For manual and automatic runs, send Claude up to three matching signal summaries
                  from separate incidents in this repository and environment within 30 minutes. Uses
                  stored signals only.
                </p>
              </fieldset>
              <fieldset className="min-w-0 space-y-2 rounded border p-3">
                <legend>Read-only MCP lookup</legend>
                <label>
                  Execution budget (seconds)
                  <input
                    type="number"
                    name="mcp_seconds"
                    min={0}
                    max={60}
                    defaultValue={p.mcp_seconds ?? 0}
                    className={field}
                  />
                </label>
                <p className={muted}>
                  0 disables lookups. Choose 5–60 seconds, at most half the investigation timeout.
                  Each run may use one approved tool matching the service and environment, charged
                  to MCP limits. Approve tools in Integrations. Up to three recent results go to
                  Claude.
                </p>
              </fieldset>
              <fieldset className="min-w-0 space-y-2 rounded border p-3">
                <legend>Exa search via Fly Sprites · optional</legend>
                <p className={muted}>
                  In Fly → Sprites → Connectors, configure Exa and restrict access to this name
                  prefix only. Never enter an API key here.
                </p>
                <code className="break-all">{data.exa_prefix}</code>
                <label className="grid gap-1">
                  Fly Exa gateway URL
                  <input
                    className={field}
                    name="exa_gateway"
                    type="url"
                    defaultValue={p.exa_gateway}
                    placeholder="http://sprite.internal/v1/gateway/exa/conn_…"
                  />
                </label>
                <label className="grid gap-1">
                  Public search query
                  <input
                    className={field}
                    name="exa_query"
                    defaultValue={p.exa_query}
                    maxLength={240}
                    placeholder="PostgreSQL connection pool timeout troubleshooting"
                  />
                </label>
                <p className={muted}>
                  Each manual or automatic run sends this exact query to Exa and may incur charges.
                  Use public terms only. Clear both fields to disable.
                </p>
              </fieldset>
              <label className="grid gap-1">
                Always-on investigations
                <select name="watch" defaultValue={p.watch} className={field}>
                  <option value="">Off · manual only</option>
                  <option value="critical">Critical incidents</option>
                  <option value="error">Error and critical incidents</option>
                </select>
              </label>
              <p className={muted}>
                With AI enabled, saving starts monitoring new open incidents under your GitHub
                account. Runs use the shared daily budget. Only you can read your reports. Manual
                runs require publication approval.
              </p>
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
              <fieldset className="grid gap-2">
                <legend>Automatic Linear issues</legend>
                <p className={muted}>
                  With monitoring on, send automatic Sentry reports and source references to this
                  team. Leave both fields blank to turn off. Re-enter the key on each save.
                </p>
                <label>
                  <input type="checkbox" name="linear_all" defaultChecked={p.linear_all ?? false} />{" "}
                  Include all monitored sources on this repository, including Grafana, OpenTelemetry
                  and MCP
                </label>
                <label>
                  Linear team UUID
                  <input className={field} name="linear_team" defaultValue={p.linear_team ?? ""} />
                </label>
                <label>
                  Linear API key (stored encrypted)
                  <input
                    className={field}
                    type="password"
                    name="linear_key"
                    autoComplete="new-password"
                  />
                </label>
              </fieldset>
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
              {p.watch ? "Always on · " : ""}
              {p.model} · {data.used} of {p.daily} workspace runs today
            </span>
          </div>
          {state.reason ? <p role="status">{state.reason}</p> : null}
          {fallback && (
            <div className="space-y-2 border-l-2 border-amber-600 pl-3">
              <p>
                The latest run failed. Review the previous result before spending another workspace
                run.
              </p>
              <button
                type="button"
                className="underline"
                onClick={() => {
                  const details = previous.current;
                  if (details) {
                    details.open = true;
                    details.querySelector("summary")?.focus();
                    details.scrollIntoView({ block: "start" });
                  }
                }}
              >
                Open last completed report · {fallback.commit_sha.slice(0, 8)}
              </button>
            </div>
          )}
          {data.history.length ? <h4 className="font-semibold">Your recent runs</h4> : null}
          {data.history.map((run, i) => (
            <details
              key={run.id}
              ref={run === fallback ? previous : undefined}
              open={i === 0}
              className="space-y-3 border-t border-emerald-950/20 pt-3"
            >
              <summary className="cursor-pointer">
                {run.automatic ? "Automatic" : "Manual"} · {run.status} · {run.model} ·{" "}
                {formatTime(run.created_at)}
              </summary>
              <Report run={run} repo={repo} head={data.head} />
              {run.report ? (
                <IssueEditor scope={scope} repo={repo} run={run} issues={data.issues} />
              ) : null}
            </details>
          ))}
        </>
      ) : null}
    </section>
  );
}
