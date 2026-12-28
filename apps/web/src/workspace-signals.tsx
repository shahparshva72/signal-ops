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
import {
  Badge,
  ConfirmAction,
  Disclosure,
  PageHeader,
  ProblemNote,
  formatTime,
  muted,
  severityTone,
} from "./ui.tsx";
import { Button } from "./components/ui/button.tsx";
import { Card, CardContent } from "./components/ui/card.tsx";
import { Checkbox } from "./components/ui/checkbox.tsx";
import { Input } from "./components/ui/input.tsx";
import { NativeSelect } from "./components/ui/native-select.tsx";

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
      <Disclosure compact title="Optional · Find Sentry Cloud projects" className="mt-4">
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
          <Input
            name="organization"
            required
            placeholder="Organization slug"
            aria-label="Sentry organization"
          />
          <Input
            name="token"
            type="password"
            autoComplete="off"
            required
            placeholder="Project read token (used once)"
            aria-label="Sentry API token"
          />
          <Button
            type="submit"
            variant="outline"
            className="justify-self-start"
            disabled={projects.waiting}
          >
            List projects
          </Button>
        </form>
        {problem ? <ProblemNote problem={problem} /> : null}
        {projects._tag === "Success" ? (
          <p className={muted}>
            Loaded {projects.value.length} projects from the first page. Choose a suggestion below
            or enter an ID.
          </p>
        ) : null}
      </Disclosure>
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
      <PageHeader
        eyebrow={integrations ? "Workspace" : "Monitor"}
        title={integrations ? "Integrations" : "Signals"}
        titleID="signal-heading"
        description={
          integrations
            ? "Connect monitoring providers, custom MCP servers, and ingestion sources to workspace repositories."
            : "Review incoming signal groups, inspect repository context, and start focused investigations."
        }
        actions={
          <>
            {!integrations ? (
              <Button asChild variant="outline" size="sm">
                <a href="#integrations">Manage integrations</a>
              </Button>
            ) : null}
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={feed.waiting}
              onClick={() => refresh()}
            >
              Refresh
            </Button>
          </>
        }
      />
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
          <Card size="sm">
            <CardContent>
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
                        <Disclosure compact title="Incident defaults">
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
                              Only fills missing values on future deliveries. These labels are
                              visible to workspace members. Changing environment can start a
                              separate group.
                            </p>
                            {["service", "environment", "release"].map((name) => (
                              <label className="grid gap-1 capitalize" key={name}>
                                {name}
                                <Input
                                  name={name}
                                  maxLength={128}
                                  defaultValue={source.incident_defaults?.[name] ?? ""}
                                />
                              </label>
                            ))}
                            <Button
                              className="justify-self-start"
                              size="sm"
                              disabled={result.waiting}
                            >
                              Save defaults
                            </Button>
                          </form>
                        </Disclosure>
                        {source.kind === "mcp" ? (
                          <ManagedMCP
                            initial={
                              result._tag === "Success" && result.value.id === source.id && !local
                            }
                            path={path + "/sources/" + source.id + "/mcp"}
                            onIngest={refresh}
                          />
                        ) : null}
                        <ConfirmAction
                          trigger={
                            <Button
                              type="button"
                              variant="destructive"
                              size="sm"
                              disabled={result.waiting}
                            >
                              Remove
                            </Button>
                          }
                          title={`Remove ${source.project}?`}
                          description="Remove this source and permanently delete its signals and investigation links."
                          confirmLabel="Remove source"
                          busy={result.waiting}
                          onConfirm={() => {
                            setFilter("");
                            send({ method: "DELETE", suffix: "/sources/" + source.id });
                          }}
                        />
                      </div>
                    ))}
                </div>
              ))}
              <h3 className="mt-5 font-semibold">Add integration</h3>
              <div className="flex flex-wrap gap-2 mt-2">
                {providers.map(([value, label]) => (
                  <Button
                    type="button"
                    variant={kind === value ? "default" : "outline"}
                    size="sm"
                    key={value}
                    aria-pressed={kind === value}
                    onClick={() => setKind(value)}
                  >
                    {label}
                  </Button>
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
                  <Input
                    required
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
                  <NativeSelect
                    required
                    className="w-full"
                    name="repository"
                    aria-label="Mapped repository"
                  >
                    {active.map((repo) => (
                      <option key={repo.id} value={repo.id}>
                        {repo.full_name}
                      </option>
                    ))}
                  </NativeSelect>
                  {kind === "mcp" ? (
                    <label>
                      <Checkbox checked={local} onChange={(e) => setLocal(e.target.checked)} /> Use
                      my own local bridge instead of Sprites
                    </label>
                  ) : null}
                  {kind === "mcp" && !local ? (
                    <ConnectionFields />
                  ) : (
                    <Input
                      required
                      type="password"
                      autoComplete="new-password"
                      minLength={24}
                      maxLength={512}
                      name="secret"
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
                  <Button
                    type="submit"
                    className="justify-self-start"
                    disabled={result.waiting || (kind === "mcp" && !local && !canRun)}
                  >
                    {kind === "mcp" && !local ? "Connect and discover tools" : "Connect source"}
                  </Button>
                </form>
              ) : (
                <p className="mt-4">Connect an active repository first.</p>
              )}
            </CardContent>
          </Card>
        </div>
      ) : null}
      {!integrations && data ? (
        <>
          <NativeSelect
            aria-label="Filter signals by source"
            value={filter}
            onChange={(event) => setFilter(event.target.value)}
          >
            <option value="">All sources · latest 100 groups</option>
            {data.sources.map((source) => (
              <option key={source.id} value={source.id}>
                {source.kind} · {source.project}
              </option>
            ))}
          </NativeSelect>
          {events.length === 0 ? (
            <p className={muted}>No signals in this view. Refresh after sending a delivery.</p>
          ) : null}
          {events.map((event) => {
            const source = data.sources.find((s) => s.id === event.source_id);
            return (
              <Card key={event.id} size="sm">
                <CardContent className="space-y-2">
                  <p className={muted}>
                    {source?.kind} · {source?.project} → {source?.full_name}
                  </p>
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge tone={severityTone(event.severity)}>{event.severity}</Badge>
                    <h3 className="font-medium break-words">{event.title}</h3>
                  </div>
                  <p className={muted}>
                    {event.occurrences} deliveries · First {formatTime(event.first_seen)} · Latest{" "}
                    {formatTime(event.last_seen)}
                  </p>
                  {event.investigated_at ? (
                    <p>Last investigated {formatTime(event.investigated_at)}</p>
                  ) : null}
                  {manager ? (
                    <div className="flex flex-wrap items-center gap-2 pt-1">
                      <Button
                        variant="outline"
                        size="sm"
                        type="button"
                        disabled={result.waiting}
                        onClick={() => {
                          setSelected(event.id);
                          send({ suffix: "/signals/" + event.id + "/investigate", method: "POST" });
                        }}
                      >
                        View saved context
                      </Button>
                      {source ? (
                        <Button
                          variant="outline"
                          size="sm"
                          type="button"
                          aria-expanded={investigation === event.id}
                          onClick={() =>
                            setInvestigation(investigation === event.id ? "" : event.id)
                          }
                        >
                          {investigation === event.id ? "Close investigation" : "AI investigation"}
                        </Button>
                      ) : null}
                    </div>
                  ) : null}
                  {manager && source && investigation === event.id ? (
                    <InvestigationPanel
                      scope={path + "/signals/" + event.id + "/investigations#" + userID}
                      repo={source.full_name}
                    />
                  ) : null}
                  {manager && report?.id === event.id && report.memory ? (
                    <div className="space-y-2 rounded border border-border p-4">
                      <h4>Repository context · {report.commit?.slice(0, 8)}</h4>
                      {report.commit !== report.head ? (
                        <p>
                          Repository has changed since analysis. Current HEAD is{" "}
                          {report.head?.slice(0, 8)}.
                        </p>
                      ) : null}
                      {signalContext(event.title, report.memory).map(
                        ({ section, value, matches }) => (
                          <Disclosure
                            compact
                            key={section}
                            open={matches.length > 0}
                            title={
                              <span className="capitalize">
                                {section}
                                {matches.length > 0 ? " · matched " + matches.join(", ") : ""}
                              </span>
                            }
                          >
                            <p className="whitespace-pre-wrap">{value}</p>
                          </Disclosure>
                        ),
                      )}
                    </div>
                  ) : null}
                </CardContent>
              </Card>
            );
          })}
        </>
      ) : null}
    </section>
  );
}
