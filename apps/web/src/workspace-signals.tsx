import { InvestigationPanel } from "./investigation-panel.tsx";
import { ExecutionPolicy, policyFor } from "./mcp-policy.tsx";
import { resetOnSuccess } from "./form-submit.ts";
import { ConnectionFields, connectionInput } from "./mcp-connection.tsx";
import { ManagedMCP } from "./managed-mcp.tsx";
import { useState } from "react";
import { useAtomRefresh, useAtomSet, useAtomValue } from "@effect/atom-react";
import { Effect, Schema } from "effect";
import { Atom } from "effect/reactivity";
import { requestJson } from "./api.ts";
import { whenSignedIn, withSession } from "./auth-atoms.ts";
import { signalContext } from "./signal-context.ts";
import { resultProblem } from "./auth-messages.ts";
import { mutateJson } from "./workspace-api.ts";
import { workspaceDetailFor, workspaceRepositoriesFor } from "./workspace-atoms.ts";
import { can } from "./workspace-permissions.ts";
import { field, muted, formatTime, ProblemNote } from "./ui.tsx";

const Source = Schema.Struct({
  incident_defaults: Schema.optional(Schema.Record(Schema.String, Schema.String)),
  id: Schema.String,
  kind: Schema.String,
  project: Schema.String,
  full_name: Schema.String,
  status: Schema.String,
});
const Signal = Schema.Struct({
  id: Schema.String,
  source_id: Schema.String,
  title: Schema.String,
  severity: Schema.String,
  occurrences: Schema.Number,
  first_seen: Schema.String,
  last_seen: Schema.String,
  investigated_at: Schema.NullOr(Schema.String),
});
const Feed = Schema.Struct({ sources: Schema.Array(Source), events: Schema.Array(Signal) });
const Result = Schema.Struct({
  id: Schema.String,
  memory: Schema.optional(Schema.Record(Schema.String, Schema.String)),
  commit: Schema.optional(Schema.String),
  head: Schema.optional(Schema.String),
});
const feedFor = Atom.family((path: string) =>
  Atom.make((get) =>
    whenSignedIn<typeof Feed.Type | null>(get, requestJson(Feed, path + "/signals"), null),
  ).pipe(Atom.refreshOnWindowFocus),
);
type Action = { suffix: string; method: "POST" | "DELETE"; body?: unknown };
const actionsFor = Atom.family((key: string) => {
  const path = key.slice(0, key.indexOf("#"));
  return Atom.fn<Action>()(({ suffix, method, body }, { registry }) =>
    withSession(registry, (csrf) => mutateJson(Result, path + suffix, method, csrf, body)).pipe(
      Effect.tap(() => Effect.sync(() => registry.refresh(feedFor(path)))),
    ),
  );
});

const projectsFor = Atom.family((path: string) =>
  Atom.fn<{ organization: string; token: string }>()((input, { registry }) =>
    withSession(registry, (csrf) =>
      mutateJson(
        Schema.Array(Schema.Struct({ id: Schema.String, slug: Schema.String })),
        path + "/sources/sentry/projects",
        "POST",
        csrf,
        input,
      ),
    ),
  ),
);

function SentryProjects({ path }: { path: string }) {
  const fetchProjects = useAtomSet(projectsFor(path), { mode: "promiseExit" });
  const projects = useAtomValue(projectsFor(path));
  const problem = resultProblem(projects);
  return (
    <>
      <details className="mt-4">
        <summary className="cursor-pointer">Optional · Find Sentry Cloud projects</summary>
        <form
          className="mt-2 grid gap-2"
          onSubmit={(event) => {
            event.preventDefault();
            const fields = new FormData(event.currentTarget);
            void resetOnSuccess(
              event.currentTarget,
              fetchProjects({
                organization: String(fields.get("organization")),
                token: String(fields.get("token")),
              }),
            );
          }}
        >
          <input
            name="organization"
            className={field}
            required
            placeholder="Organization slug"
            aria-label="Sentry organization"
          />
          <input
            name="token"
            type="password"
            autoComplete="off"
            className={field}
            required
            placeholder="Project read token (used once)"
            aria-label="Sentry API token"
          />
          <button type="submit" className="button" disabled={projects.waiting}>
            List projects
          </button>
        </form>
        {problem ? <ProblemNote problem={problem} /> : null}
        {projects._tag === "Success" ? (
          <p className={muted}>
            Loaded {projects.value.length} projects from the first page. Choose a suggestion below
            or enter an ID.
          </p>
        ) : null}
      </details>
      <datalist id="sentry-projects">
        {projects._tag === "Success"
          ? projects.value.map((project) => (
              <option key={project.id} value={project.id}>
                {project.slug}
              </option>
            ))
          : null}
      </datalist>
    </>
  );
}

const providers = [
  ["sentry", "Sentry issues"],
  ["grafana", "Grafana alerts"],
  ["posthog", "PostHog events"],
  ["otlp", "OpenTelemetry logs (JSON)"],
  ["mcp", "Custom MCP server"],
  ["generic", "Custom webhook"],
] as const;

export function WorkspaceSignals({
  workspaceID,
  userID,
  integrations = false,
}: {
  workspaceID: string;
  userID: string;
  integrations?: boolean;
}) {
  const path = `/api/workspaces/${encodeURIComponent(workspaceID)}`;
  const feed = useAtomValue(feedFor(path));
  const refresh = useAtomRefresh(feedFor(path));
  const detail = useAtomValue(workspaceDetailFor(workspaceID));
  const repositories = useAtomValue(workspaceRepositoriesFor(workspaceID));
  const action = actionsFor(path + "#" + userID);
  const send = useAtomSet(action);
  const create = useAtomSet(action, { mode: "promiseExit" });
  const access = useAtomValue(policyFor(path));
  const canRun = access._tag === "Success" && access.value?.enabled;
  const result = useAtomValue(action);
  const [kind, setKind] = useState("sentry");
  const [filter, setFilter] = useState("");
  const [investigation, setInvestigation] = useState("");
  const [selected, setSelected] = useState("");
  const problem = resultProblem(feed) ?? resultProblem(result);
  const [local, setLocal] = useState(false);
  const manager = detail._tag === "Success" && can(detail.value.role, "manageRepositories");
  const data = feed._tag === "Success" ? feed.value : null;
  const active =
    repositories._tag === "Success" ? repositories.value.filter((r) => r.status === "active") : [];
  const report =
    result._tag === "Success" && result.value.id === selected && !result.waiting
      ? result.value
      : null;
  const events = data?.events.filter((event) => !filter || event.source_id === filter) ?? [];
  return (
    <section className="space-y-5" aria-labelledby="signal-heading">
      <div className="flex items-center justify-between">
        <h2 id="signal-heading" className="text-xl font-semibold">
          {integrations ? "Integrations" : "Signals"}
        </h2>
        {!integrations ? (
          <a href="#integrations" className="button">
            Manage integrations
          </a>
        ) : null}
        <button type="button" className="button" disabled={feed.waiting} onClick={() => refresh()}>
          Refresh
        </button>
      </div>
      {problem ? <ProblemNote problem={problem} /> : null}
      {feed.waiting ? <p role="status">Loading signals…</p> : null}
      {integrations && data && !manager ? (
        <p>Only workspace owners and admins can configure integrations.</p>
      ) : null}
      {integrations && manager && data ? (
        <div className="space-y-4">
          <ExecutionPolicy path={path} />
          <h3 className="font-semibold">Native integrations</h3>
          <p>
            GitHub ·{" "}
            <a className="underline" href="#repositories">
              Manage repositories
            </a>
          </p>
          <section className="rounded border border-emerald-950/20 p-4">
            {["native", "custom"].map((group) => (
              <div key={group}>
                {group === "custom" ? (
                  <h3 className="mt-5 font-semibold">Custom MCP servers</h3>
                ) : null}
                {data.sources
                  .filter((source) => (source.kind === "mcp") === (group === "custom"))
                  .map((source) => (
                    <div key={source.id} className="my-4 space-y-1">
                      <p>
                        {source.kind} · {source.project} → {source.full_name} ({source.status})
                      </p>
                      <code className="block break-all text-sm">
                        {window.location.origin}/api/ingest/{source.id}
                      </code>
                      <details>
                        <summary className="cursor-pointer">Incident defaults</summary>
                        <form
                          className="grid gap-2 py-3"
                          key={JSON.stringify(source.incident_defaults)}
                          onSubmit={(e) => {
                            e.preventDefault();
                            send({
                              method: "POST",
                              suffix: "/sources/" + source.id + "/incident-defaults",
                              body: Object.fromEntries(new FormData(e.currentTarget)),
                            });
                          }}
                        >
                          <p className={muted}>
                            Only fills missing values on future deliveries. These labels are visible
                            to workspace members. Changing environment can start a separate group.
                          </p>
                          {["service", "environment", "release"].map((name) => (
                            <label className="grid gap-1 capitalize" key={name}>
                              {name}
                              <input
                                className={field}
                                name={name}
                                maxLength={128}
                                defaultValue={source.incident_defaults?.[name] ?? ""}
                              />
                            </label>
                          ))}
                          <button className="button justify-self-start" disabled={result.waiting}>
                            Save defaults
                          </button>
                        </form>
                      </details>
                      {source.kind === "mcp" ? (
                        <ManagedMCP
                          initial={
                            result._tag === "Success" && result.value.id === source.id && !local
                          }
                          path={path + "/sources/" + source.id + "/mcp"}
                          onIngest={refresh}
                        />
                      ) : null}
                      <button
                        type="button"
                        className="button"
                        disabled={result.waiting}
                        onClick={() => {
                          if (
                            window.confirm(
                              "Remove this source and permanently delete its signals and investigation links?",
                            )
                          ) {
                            setFilter("");
                            send({ method: "DELETE", suffix: "/sources/" + source.id });
                          }
                        }}
                      >
                        Remove
                      </button>
                    </div>
                  ))}
              </div>
            ))}
            <h3 className="mt-5 font-semibold">Add integration</h3>
            <div className="flex flex-wrap gap-2 mt-2">
              {providers.map(([value, label]) => (
                <button
                  type="button"
                  className="button"
                  key={value}
                  aria-pressed={kind === value}
                  onClick={() => setKind(value)}
                >
                  {kind === value ? "✓ " : ""}
                  {label}
                </button>
              ))}
            </div>
            {kind === "sentry" && active.length > 0 ? <SentryProjects path={path} /> : null}
            {active.length ? (
              <form
                key={kind}
                className="mt-4 grid gap-3"
                onSubmit={(event) => {
                  event.preventDefault();
                  const form = new FormData(event.currentTarget);
                  void resetOnSuccess(
                    event.currentTarget,
                    create({
                      method: "POST",
                      suffix: "/sources",
                      body: {
                        kind,
                        project: form.get("project"),
                        repository_id: Number(form.get("repository")),
                        secret: form.get("secret") ?? "",
                        ...(kind === "mcp" && !local ? connectionInput(form) : {}),
                      },
                    }),
                  );
                }}
              >
                <input
                  required
                  className={field}
                  name="project"
                  list={kind === "sentry" ? "sentry-projects" : undefined}
                  aria-label="Project"
                  placeholder={
                    kind === "sentry"
                      ? "Sentry project ID or slug"
                      : "Unique project or stream name"
                  }
                  maxLength={120}
                />
                <select required className={field} name="repository" aria-label="Mapped repository">
                  {active.map((repo) => (
                    <option key={repo.id} value={repo.id}>
                      {repo.full_name}
                    </option>
                  ))}
                </select>
                {kind === "mcp" ? (
                  <label>
                    <input
                      type="checkbox"
                      checked={local}
                      onChange={(e) => setLocal(e.target.checked)}
                    />{" "}
                    Use my own local bridge instead of Sprites
                  </label>
                ) : null}
                {kind === "mcp" && !local ? (
                  <ConnectionFields />
                ) : (
                  <input
                    required
                    type="password"
                    autoComplete="new-password"
                    minLength={24}
                    maxLength={512}
                    name="secret"
                    className={field}
                    aria-label="Source secret"
                    placeholder={
                      kind === "sentry"
                        ? "Internal integration client secret"
                        : "Unique random bearer token"
                    }
                  />
                )}
                <p className={muted}>
                  Signal titles are visible to workspace members. Redact sensitive data before
                  sending.
                </p>
                <button
                  type="submit"
                  disabled={result.waiting || (kind === "mcp" && !local && !canRun)}
                  className="button"
                >
                  {kind === "mcp" && !local ? "Connect and discover tools" : "Connect source"}
                </button>
              </form>
            ) : (
              <p className="mt-4">Connect an active repository first.</p>
            )}
          </section>
        </div>
      ) : null}
      {!integrations && data ? (
        <>
          <select
            aria-label="Filter signals by source"
            className={field}
            value={filter}
            onChange={(event) => setFilter(event.target.value)}
          >
            <option value="">All sources · latest 100 groups</option>
            {data.sources.map((source) => (
              <option key={source.id} value={source.id}>
                {source.kind} · {source.project}
              </option>
            ))}
          </select>
          {events.length === 0 ? (
            <p className={muted}>No signals in this view. Refresh after sending a delivery.</p>
          ) : null}
          {events.map((event) => {
            const source = data.sources.find((s) => s.id === event.source_id);
            return (
              <article key={event.id} className="space-y-2 border-t border-emerald-950/20 py-4">
                <p className={muted}>
                  {source?.kind} · {source?.project} → {source?.full_name}
                </p>
                <h3 className="font-medium break-words">
                  <span className="mr-2 uppercase">{event.severity}</span>
                  {event.title}
                </h3>
                <p className={muted}>
                  {event.occurrences} deliveries · First {formatTime(event.first_seen)} · Latest{" "}
                  {formatTime(event.last_seen)}
                </p>
                {event.investigated_at ? (
                  <p>Last investigated {formatTime(event.investigated_at)}</p>
                ) : null}
                {manager ? (
                  <button
                    className="button"
                    type="button"
                    disabled={result.waiting}
                    onClick={() => {
                      setSelected(event.id);
                      send({ suffix: "/signals/" + event.id + "/investigate", method: "POST" });
                    }}
                  >
                    View saved context
                  </button>
                ) : null}
                {manager && source ? (
                  <div className="space-y-3">
                    <button
                      className="button"
                      type="button"
                      aria-expanded={investigation === event.id}
                      onClick={() => setInvestigation(investigation === event.id ? "" : event.id)}
                    >
                      {investigation === event.id ? "Close investigation" : "AI investigation"}
                    </button>
                    {investigation === event.id ? (
                      <InvestigationPanel
                        scope={path + "/signals/" + event.id + "/investigations#" + userID}
                        repo={source.full_name}
                      />
                    ) : null}
                  </div>
                ) : null}
                {manager && report?.id === event.id && report.memory ? (
                  <div className="space-y-2 rounded border border-emerald-950/20 p-4">
                    <h4>Repository context · {report.commit?.slice(0, 8)}</h4>
                    {report.commit !== report.head ? (
                      <p>
                        Repository has changed since analysis. Current HEAD is{" "}
                        {report.head?.slice(0, 8)}.
                      </p>
                    ) : null}
                    {signalContext(event.title, report.memory).map(
                      ({ section, value, matches }) => (
                        <details key={section} open={matches.length > 0}>
                          <summary className="cursor-pointer capitalize">
                            {section}
                            {matches.length > 0 ? " · matched " + matches.join(", ") : ""}
                          </summary>
                          <p className="whitespace-pre-wrap">{value}</p>
                        </details>
                      ),
                    )}
                  </div>
                ) : null}
              </article>
            );
          })}
        </>
      ) : null}
    </section>
  );
}
