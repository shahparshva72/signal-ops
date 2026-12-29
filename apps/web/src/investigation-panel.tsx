import { IssueEditor } from "./issue-editor.tsx";
import { useEffect, useState, type ReactNode } from "react";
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
import { checkboxLabel, fieldLabel, formHint, formatTime, ProblemNote } from "./ui.tsx";
import { Disclosure } from "./workspace-ui.tsx";
import { Button } from "./components/ui/button.tsx";
import { Checkbox } from "./components/ui/checkbox.tsx";
import { Input } from "./components/ui/input.tsx";
import { NativeSelect } from "./components/ui/native-select.tsx";
import { Textarea } from "./components/ui/textarea.tsx";

function ReportSection({ title, children }: { title: ReactNode; children: ReactNode }) {
  return (
    <section className="space-y-2 rounded-md border bg-background/70 p-3 text-sm">
      <h5 className="font-semibold">{title}</h5>
      {children}
    </section>
  );
}

function Report({ run, repo, head }: { run: View["history"][number]; repo: string; head: string }) {
  const report = run.report;
  return (
    <div className="space-y-4 break-words text-sm">
      <p className={formHint}>
        Source {run.commit_sha.slice(0, 8)} · Memory {run.memory_sha.slice(0, 8)}
      </p>
      {run.commit_sha !== run.memory_sha ? (
        <p className="rounded-md border border-warning/25 bg-warning/5 px-3 py-2 text-xs text-warning">
          Memory is from a different revision.
        </p>
      ) : null}
      {run.commit_sha !== head ? (
        <p className="rounded-md border border-warning/25 bg-warning/5 px-3 py-2 text-xs text-warning">
          The repository has changed since this run.
        </p>
      ) : null}
      {run.failure ? (
        <p
          role="alert"
          className="rounded-md border border-destructive/25 bg-destructive/5 px-3 py-2 text-xs text-destructive"
        >
          {failures[run.failure] ?? "Investigation failed."}
        </p>
      ) : null}
      {report ? (
        <>
          {report.recall ? (
            <ReportSection
              title={
                <>
                  Incident memory ·{" "}
                  {report.recall.mode === "fallback"
                    ? "Local (Pinecone unavailable)"
                    : report.recall.mode === "local"
                      ? "Local"
                      : report.recall.mode === "sprites"
                        ? "Pinecone via Sprites"
                        : "Pinecone direct"}
                </>
              }
            >
              {report.recall.sources.length ? (
                <>
                  <p className={formHint}>Earlier reports supplied as unverified context</p>
                  <ul className="space-y-1">
                    {report.recall.sources.map((item) => (
                      <li key={item.id}>
                        {item.title} · {item.commit.slice(0, 8)}
                      </li>
                    ))}
                  </ul>
                </>
              ) : (
                <p className={formHint}>No earlier reports supplied.</p>
              )}
            </ReportSection>
          ) : null}
          {report.exa !== undefined ? (
            <ReportSection title="Exa · external background">
              {report.exa_omitted ? (
                <p className="rounded-md border border-warning/25 bg-warning/5 px-3 py-2 text-xs text-warning">
                  These results exceeded the context limit. Claude did not receive them.
                </p>
              ) : null}
              {report.exa?.length ? (
                <ul className="space-y-1">
                  {report.exa.map((source, i) => (
                    <li key={i}>
                      <a className="underline" target="_blank" rel="noreferrer" href={source.url}>
                        {source.title} · {source.url}
                      </a>
                    </li>
                  ))}
                </ul>
              ) : (
                <p className={formHint}>
                  {report.exa === null
                    ? "Search unavailable. Check Fly connector access."
                    : "No usable search results."}
                </p>
              )}
            </ReportSection>
          ) : null}
          <ReportSection title="Reported observations">
            <ul className="list-disc space-y-1 pl-5">
              {report.evidence.map((fact, i) => (
                <li key={i}>{fact}</li>
              ))}
            </ul>
          </ReportSection>
          <ReportSection title={`Hypothesis · ${report.confidence} confidence`}>
            <p>{report.hypothesis}</p>
            {report.references.length ? (
              <ul className="space-y-1 font-mono text-xs">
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
              <p className={formHint}>No source lines cited.</p>
            )}
          </ReportSection>
          <ReportSection title="Suggested reproduction steps · untested">
            {report.steps.length ? (
              <ol className="list-decimal space-y-1 pl-5">
                {report.steps.map((step, i) => (
                  <li key={i}>{step}</li>
                ))}
              </ol>
            ) : (
              <p className={formHint}>Insufficient evidence to suggest steps.</p>
            )}
          </ReportSection>
          <ReportSection title="Suggested fix">
            <p>{report.fix}</p>
          </ReportSection>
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
    <Disclosure
      compact
      title={
        <>
          My incident memory ·{" "}
          {saved === "sprites"
            ? "Pinecone via Sprites"
            : saved === "pinecone"
              ? "Pinecone"
              : saved === "local"
                ? "Local"
                : "Off"}
        </>
      }
    >
      <form
        className="grid gap-3 pt-4"
        onSubmit={(e) => {
          e.preventDefault();
          save(memoryInput(new FormData(e.currentTarget)));
          e.currentTarget.reset();
        }}
      >
        <p className={formHint}>
          Use up to three of your previous investigations for this repository in manual and
          automatic reports. Local matching runs on the server. Changing providers removes your
          saved Pinecone key.
        </p>
        <label className={fieldLabel}>
          Previous reports
          <NativeSelect name="mode" value={mode} onChange={(e) => setMode(e.target.value)}>
            <option value="off">Off</option>
            <option value="local">Local · shared title words</option>
            <option value="sprites">Pinecone via Fly Sprites</option>
            <option value="pinecone">Pinecone direct</option>
          </NativeSelect>
        </label>
        {mode === "sprites" ? (
          <>
            <p className={formHint}>
              In Fly → Sprites → Connectors, add Pinecone and grant only this personal Sprite name
              prefix. Keep the API key in Fly.
            </p>
            <code className="break-all">{prefix}</code>
            <label className={fieldLabel}>
              Pinecone gateway URL
              <Input
                type="url"
                name="gateway"
                required
                placeholder="http://sprite.internal/v1/gateway/pinecone/…"
              />
            </label>
            <p className={formHint}>
              The current and up to 20 previous titles go to a dedicated Sprite and Pinecone. Titles
              may be sensitive. Charges may apply. If reranking is unavailable, matching runs
              locally.
            </p>
          </>
        ) : null}
        {mode === "pinecone" ? (
          <>
            <p className={formHint}>
              Each eligible run sends the current title and up to 20 prior titles to Pinecone.
              Titles may contain sensitive data. Charges may apply. Local matching takes over if the
              request fails.
            </p>
            <label className={fieldLabel}>
              Pinecone API key
              <Input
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
        <Button disabled={busy} className="justify-self-start">
          Save my memory preferences
        </Button>
      </form>
    </Disclosure>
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
      className="space-y-4 rounded-lg border border-border bg-card/50 p-4"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h4 className="font-semibold">AI investigation · {repo}</h4>
        <Button
          type="button"
          variant="link"
          size="sm"
          className="h-auto px-0"
          disabled={busy}
          onClick={refresh}
        >
          Refresh history
        </Button>
      </div>
      {problem ? <ProblemNote problem={problem} /> : null}
      {!data && view.waiting ? <p role="status">Checking GitHub access…</p> : null}
      {data && p && state ? (
        <>
          <p className={formHint}>
            Uses saved repository analysis, nearby signals and bounded source excerpts from this
            repository. Claude receives this context through a disposable Sprite. Review all
            suggestions before acting.
          </p>
          {data.monitoring ? (
            <section
              aria-label="Monitoring status"
              className="space-y-1 rounded-md border bg-muted/30 p-3 text-sm break-words"
            >
              <h5 className="font-semibold">
                {monitoringStatus(data)} ·{" "}
                {p.watch === "critical" ? "Critical only" : "Errors and critical"}
              </h5>
              <p>
                Managed by @{data.monitoring.owner} since {formatTime(data.monitoring.since)}
              </p>
              <p className={formHint}>
                Last scheduler scan ·{" "}
                {data.monitoring.last_scan
                  ? formatTime(data.monitoring.last_scan)
                  : "None since activation"}
              </p>
              <p className={formHint}>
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
          <Disclosure open={!p.enabled} title="Investigation settings">
            <form
              key={JSON.stringify(p)}
              className="grid gap-3 pt-4"
              onSubmit={(e) => {
                e.preventDefault();
                action({ method: "PUT", body: settingsInput(new FormData(e.currentTarget)) });
              }}
            >
              <label className={checkboxLabel}>
                <Checkbox className="mt-0.5" name="enabled" defaultChecked={p.enabled} /> Enable AI
                for {repo}
              </label>
              <fieldset className="min-w-0 space-y-3 rounded-md border bg-muted/20 p-3">
                <legend className="px-1 text-xs font-semibold">
                  Exa search via Fly Sprites · optional
                </legend>
                <p className={formHint}>
                  In Fly → Sprites → Connectors, configure Exa and restrict access to this name
                  prefix only. Never enter an API key here.
                </p>
                <code className="break-all">{data.exa_prefix}</code>
                <label className={fieldLabel}>
                  Fly Exa gateway URL
                  <Input
                    name="exa_gateway"
                    type="url"
                    defaultValue={p.exa_gateway}
                    placeholder="http://sprite.internal/v1/gateway/exa/conn_…"
                  />
                </label>
                <label className={fieldLabel}>
                  Public search query
                  <Input
                    name="exa_query"
                    defaultValue={p.exa_query}
                    maxLength={240}
                    placeholder="PostgreSQL connection pool timeout troubleshooting"
                  />
                </label>
                <p className={formHint}>
                  Each manual or automatic run sends this exact query to Exa and may incur charges.
                  Use public terms only. Clear both fields to disable.
                </p>
              </fieldset>
              <label className={fieldLabel}>
                Always-on investigations
                <NativeSelect name="watch" defaultValue={p.watch}>
                  <option value="">Off · manual only</option>
                  <option value="critical">Critical incidents</option>
                  <option value="error">Error and critical incidents</option>
                </NativeSelect>
              </label>
              <p className={formHint}>
                With AI enabled, saving starts monitoring new open incidents under your GitHub
                account. Runs use the shared daily budget. Only you can read your reports.
                Publishing requires approval.
              </p>
              <div className="grid gap-3 sm:grid-cols-2">
                <label className={fieldLabel}>
                  Model
                  <NativeSelect name="model" defaultValue={p.model}>
                    {["haiku", "sonnet", "opus"].map((m) => (
                      <option key={m} value={m}>
                        {m}
                      </option>
                    ))}
                  </NativeSelect>
                </label>
                <label className={fieldLabel}>
                  Workspace runs per UTC day
                  <Input
                    name="daily"
                    required
                    type="number"
                    min={1}
                    max={100}
                    defaultValue={p.daily}
                  />
                </label>
                <label className={fieldLabel}>
                  Timeout (seconds)
                  <Input
                    name="timeout"
                    required
                    type="number"
                    min={30}
                    max={600}
                    defaultValue={p.timeout}
                  />
                </label>
                <label className={fieldLabel}>
                  Prompt limit (KiB)
                  <Input
                    name="context_kib"
                    required
                    type="number"
                    min={16}
                    max={128}
                    defaultValue={p.context_kib}
                  />
                </label>
              </div>
              <label className={fieldLabel}>
                Product context
                <Textarea name="product" maxLength={4000} defaultValue={p.product} />
              </label>
              <label className={fieldLabel}>
                Investigation instructions
                <Textarea name="instructions" maxLength={4000} defaultValue={p.instructions} />
              </label>
              <p className={formHint}>
                Shared with authorized repository managers. Omit secrets. Saving changes invalidates
                outstanding investigations for this repository.
              </p>
              <Button className="justify-self-start" disabled={busy}>
                Save investigation settings
              </Button>
            </form>
          </Disclosure>
          <div className="flex flex-wrap items-center gap-3">
            <Button
              type="button"
              disabled={busy || !!state.reason}
              onClick={() => action({ method: "POST" })}
            >
              {state.label}
            </Button>
            <span className={formHint}>
              {p.watch ? "Always on · " : ""}
              {p.model} · {data.used} of {p.daily} workspace runs today
            </span>
          </div>
          {state.reason ? (
            <p role="status" className={formHint}>
              {state.reason}
            </p>
          ) : null}
          {data.history.length ? <h4 className="font-semibold">Your recent runs</h4> : null}
          {data.history.map((run, i) => (
            <Disclosure
              key={run.id}
              open={i === 0}
              title={`${run.automatic ? "Automatic" : "Manual"} · ${run.status} · ${run.model} · ${formatTime(run.created_at)}`}
              contentClassName="space-y-3"
            >
              <Report run={run} repo={repo} head={data.head} />
              {run.report ? (
                <IssueEditor scope={scope} repo={repo} run={run} issues={data.issues} />
              ) : null}
            </Disclosure>
          ))}
        </>
      ) : null}
    </section>
  );
}
