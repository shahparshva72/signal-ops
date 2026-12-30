import { ExecutionPolicy, policyFor } from "./mcp-policy.tsx";
import { resetOnSuccess } from "./form-submit.ts";
import { ConnectionFields, connectionInput } from "./mcp-connection.tsx";
import { ManagedMCP } from "./managed-mcp.tsx";
import { lazy, Suspense, useState } from "react";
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
  EmptyState,
  LoadingState,
  PageHeader,
  ProblemNote,
  checkboxLabel,
  fieldLabel,
  formHint,
  formatTime,
  muted,
  severityTone,
} from "./ui.tsx";
import { ConfirmAction, Disclosure } from "./workspace-ui.tsx";
import { Button } from "./components/ui/button.tsx";
import { Card, CardContent } from "./components/ui/card.tsx";
import { Checkbox } from "./components/ui/checkbox.tsx";
import { Input } from "./components/ui/input.tsx";
import { NativeSelect } from "./components/ui/native-select.tsx";

const loadInvestigationPanel = () =>
  import("./investigation-panel.tsx").then((module) => ({
    default: module.InvestigationPanel,
  }));
const InvestigationPanel = lazy(loadInvestigationPanel);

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
          className="mt-2 grid gap-4"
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
          <label className={fieldLabel}>
            Organization slug
            <Input name="organization" required placeholder="Organization slug" />
          </label>
          <label className={fieldLabel}>
            Project read token
            <Input
              name="token"
              type="password"
              autoComplete="off"
              required
              placeholder="Used once"
            />
          </label>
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
      {!data && feed.waiting ? <LoadingState label="Loading signals…" /> : null}
      {integrations && data && !manager ? (
        <p className={formHint}>Only workspace owners and admins can configure integrations.</p>
      ) : null}
      {integrations && manager && data ? (
        <div className="space-y-4">
          <ExecutionPolicy path={path} />
          <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border bg-card px-4 py-3">
            <div>
              <h3 className="text-sm font-semibold">Native integrations</h3>
              <p className={formHint}>GitHub repository access is managed separately.</p>
            </div>
            <Button asChild variant="outline" size="sm">
              <a href="#repositories">Manage repositories</a>
            </Button>
          </div>
          <Card size="sm">
            <CardContent className="space-y-7">
              {["native", "custom"].map((group) => {
                const sources = data.sources.filter(
                  (source) => (source.kind === "mcp") === (group === "custom"),
                );
                return (
                  <section key={group} className="space-y-3">
                    <div>
                      <h3 className="text-sm font-semibold">
                        {group === "custom" ? "Custom MCP servers" : "Provider sources"}
                      </h3>
                      <p className={formHint}>
                        {group === "custom"
                          ? "Managed or local MCP tools that produce structured monitoring signals."
                          : "Webhook and provider integrations connected to workspace repositories."}
                      </p>
                    </div>
                    {sources.length === 0 ? (
                      <div className="rounded-lg border border-dashed px-4 py-5 text-sm text-muted-foreground">
                        {group === "custom"
                          ? "No custom MCP servers are connected."
                          : "No provider sources are connected."}
                      </div>
                    ) : (
                      <div className="divide-y rounded-lg border">
                        {sources.map((source) => (
                          <article key={source.id} className="space-y-3 p-4">
                            <div className="flex flex-wrap items-start justify-between gap-3">
                              <div className="min-w-0 space-y-1">
                                <div className="flex flex-wrap items-center gap-2">
                                  <Badge tone={source.status === "active" ? "good" : "neutral"}>
                                    {source.kind}
                                  </Badge>
                                  <h4 className="text-sm font-medium break-words">
                                    {source.project}
                                  </h4>
                                </div>
                                <p className={formHint}>
                                  {source.full_name} · {source.status}
                                </p>
                              </div>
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
                            <div className="rounded-md border bg-muted/40 px-3 py-2">
                              <span className="eyebrow">Ingest URL</span>
                              <code className="mt-1 block break-all font-mono text-xs">
                                {window.location.origin}/api/ingest/{source.id}
                              </code>
                            </div>
                            <Disclosure compact title="Incident defaults" className="bg-muted/20">
                              <form
                                className="grid gap-4 py-3"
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
                                <p className={formHint}>
                                  Only fills missing values on future deliveries. These labels are
                                  visible to workspace members. Changing environment can start a
                                  separate group.
                                </p>
                                <div className="grid gap-3 sm:grid-cols-3">
                                  {["service", "environment", "release"].map((name) => (
                                    <label className={fieldLabel + " capitalize"} key={name}>
                                      {name}
                                      <Input
                                        name={name}
                                        maxLength={128}
                                        defaultValue={source.incident_defaults?.[name] ?? ""}
                                      />
                                    </label>
                                  ))}
                                </div>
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
                                  result._tag === "Success" &&
                                  result.value.id === source.id &&
                                  !local
                                }
                                path={path + "/sources/" + source.id + "/mcp"}
                                onIngest={refresh}
                              />
                            ) : null}
                          </article>
                        ))}
                      </div>
                    )}
                  </section>
                );
              })}
              <section className="space-y-4 border-t pt-6">
                <div>
                  <h3 className="text-sm font-semibold">Add integration</h3>
                  <p className={formHint}>
                    Choose a source type, map it to a repository, and store only the credential it
                    needs.
                  </p>
                </div>
                <div className="flex flex-wrap gap-2">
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
                    className="grid gap-4 rounded-lg border bg-muted/20 p-4"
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
                    <div className="grid gap-3 sm:grid-cols-2">
                      <label className={fieldLabel}>
                        Project or stream
                        <Input
                          required
                          name="project"
                          list={kind === "sentry" ? "sentry-projects" : undefined}
                          placeholder={
                            kind === "sentry"
                              ? "Sentry project ID or slug"
                              : "Unique project or stream name"
                          }
                          maxLength={120}
                        />
                      </label>
                      <label className={fieldLabel}>
                        Mapped repository
                        <NativeSelect required className="w-full" name="repository">
                          {active.map((repo) => (
                            <option key={repo.id} value={repo.id}>
                              {repo.full_name}
                            </option>
                          ))}
                        </NativeSelect>
                      </label>
                    </div>
                    {kind === "mcp" ? (
                      <label className={checkboxLabel}>
                        <Checkbox
                          className="mt-0.5"
                          checked={local}
                          onChange={(e) => setLocal(e.target.checked)}
                        />
                        Use my own local bridge instead of Sprites
                      </label>
                    ) : null}
                    {kind === "mcp" && !local ? (
                      <ConnectionFields />
                    ) : (
                      <label className={fieldLabel}>
                        Source secret
                        <Input
                          required
                          type="password"
                          autoComplete="new-password"
                          minLength={24}
                          maxLength={512}
                          name="secret"
                          placeholder={
                            kind === "sentry"
                              ? "Internal integration client secret"
                              : "Unique random bearer token"
                          }
                        />
                      </label>
                    )}
                    <p className={formHint}>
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
                  <div className="rounded-lg border border-dashed px-4 py-5 text-sm text-muted-foreground">
                    Connect an active repository before adding integrations.
                  </div>
                )}
              </section>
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
            <EmptyState title="No signals in this view">
              Refresh after sending a delivery.
            </EmptyState>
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
                    <p className="text-xs text-muted-foreground">
                      Last investigated {formatTime(event.investigated_at)}
                    </p>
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
                    <Suspense fallback={<p role="status">Loading investigation…</p>}>
                      <InvestigationPanel
                        scope={path + "/signals/" + event.id + "/investigations#" + userID}
                        repo={source.full_name}
                      />
                    </Suspense>
                  ) : null}
                  {manager && report?.id === event.id && report.memory ? (
                    <div className="space-y-3 rounded-md border bg-muted/20 p-4">
                      <h4 className="text-sm font-semibold">
                        Repository context · {report.commit?.slice(0, 8)}
                      </h4>
                      {report.commit !== report.head ? (
                        <p className="rounded-md border border-warning/25 bg-warning/5 px-3 py-2 text-xs text-warning">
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
                            <p className="whitespace-pre-wrap text-sm">{value}</p>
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
