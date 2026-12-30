import { useAtomRefresh, useAtomSet, useAtomValue } from "@effect/atom-react";
import {
  Activity,
  ArrowRight,
  ArrowUpRight,
  Check,
  CircleAlert,
  FolderGit2,
  Plus,
  ShieldCheck,
  Users,
  type LucideIcon,
} from "lucide-react";
import { describeProblem, resultProblem } from "./auth-messages.ts";
import { can } from "./workspace-permissions.ts";
import { describeAuditEvent } from "./audit-events.ts";
import {
  loadMoreAuditAtom,
  refreshWorkspaceAuditAtom,
  workspaceAuditFor,
  workspaceDetailFor,
  workspaceDetailViewFor,
  workspaceMembersFor,
  workspaceRepositoriesFor,
} from "./workspace-atoms.ts";
import { Badge, EmptyState, LoadingState, ProblemNote, formatTime, resultValue } from "./ui.tsx";
import { Button } from "./components/ui/button.tsx";
import { Card, CardContent, CardHeader, CardTitle } from "./components/ui/card.tsx";
import { Alert, AlertDescription, AlertTitle } from "./components/ui/alert.tsx";

function Metric({
  label,
  value,
  detail,
  icon: Icon,
  href,
  warning = false,
}: {
  label: string;
  value: number | string;
  detail: string;
  icon: LucideIcon;
  href: string;
  warning?: boolean;
}) {
  return (
    <a
      href={href}
      className="group rounded-xl border bg-card p-5 shadow-xs transition-colors hover:border-primary/40"
    >
      <div className="flex items-center justify-between gap-3">
        <span className="text-xs text-muted-foreground">{label}</span>
        <Icon
          className={`size-4 ${warning ? "text-warning" : "text-muted-foreground"}`}
          aria-hidden="true"
        />
      </div>
      <p
        className={`mt-5 text-3xl font-medium tracking-tight tabular-nums ${warning ? "text-warning" : ""}`}
      >
        {value}
      </p>
      <div className="mt-2 flex items-center justify-between gap-3 text-[11px] text-muted-foreground">
        <span>{detail}</span>
        <ArrowUpRight
          className="size-3.5 transition-transform group-hover:translate-x-0.5 group-hover:-translate-y-0.5"
          aria-hidden="true"
        />
      </div>
    </a>
  );
}

export function WorkspaceOverview({ workspaceID }: { workspaceID: string }) {
  const detail = useAtomValue(workspaceDetailViewFor(workspaceID));
  const members = useAtomValue(workspaceMembersFor(workspaceID));
  const repositories = useAtomValue(workspaceRepositoriesFor(workspaceID));
  const audit = useAtomValue(workspaceAuditFor(workspaceID));
  const refreshDetail = useAtomRefresh(workspaceDetailFor(workspaceID));
  const refreshAudit = useAtomSet(refreshWorkspaceAuditAtom);
  const loadMore = useAtomSet(loadMoreAuditAtom);

  if (detail._tag === "Initial") return <LoadingState label="Loading workspace…" />;
  if (detail._tag === "Failure")
    return (
      <div className="space-y-4">
        <ProblemNote
          problem={
            resultProblem(detail) ?? {
              message: "Workspace details could not be loaded.",
              reauthorize: false,
            }
          }
        />
        <Button variant="outline" disabled={detail.waiting} onClick={refreshDetail}>
          Retry workspace
        </Button>
      </div>
    );

  const value = detail.value;
  const repositoryList = resultValue(repositories);
  const memberList = resultValue(members);
  const affected = repositoryList?.filter((repository) => repository.status !== "active").length;
  const needsRepository = repositories._tag === "Success" && repositoryList?.length === 0;
  const needsTeammate =
    members._tag === "Success" && (memberList?.length ?? 0) <= 1 && can(value.role, "addMember");
  const auditValue = resultValue(audit);
  const auditProblem = resultProblem(audit);
  const repositoriesProblem = resultProblem(repositories);

  return (
    <section aria-labelledby="overview-title" className="space-y-7">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="min-w-0">
          <p className="eyebrow mb-3">Workspace overview</p>
          <h1
            id="overview-title"
            className="text-3xl font-semibold tracking-tight break-words sm:text-4xl"
          >
            {value.name}
          </h1>
          <p className="mt-3 max-w-2xl text-sm leading-relaxed whitespace-pre-line text-muted-foreground">
            {value.description ||
              "Your repositories, your team, and the context behind every signal."}
          </p>
        </div>
        {can(value.role, "manageRepositories") ? (
          <Button asChild>
            <a href="#repositories">
              <Plus className="size-3.5" aria-hidden="true" />
              Connect repository
            </a>
          </Button>
        ) : (
          <Badge>{value.role}</Badge>
        )}
      </div>

      <div className="grid gap-4 sm:grid-cols-3">
        <Metric
          label="Connected repositories"
          value={value.repository_count}
          detail="Source code in this workspace"
          icon={FolderGit2}
          href="#repositories"
        />
        <Metric
          label="Team members"
          value={value.member_count}
          detail="People with workspace access"
          icon={Users}
          href="#members"
        />
        <Metric
          label="Repository access"
          value={affected === undefined ? "—" : affected > 0 ? affected : "Clear"}
          detail={
            affected === undefined
              ? "Access status not available yet"
              : affected > 0
                ? "Associations need your attention"
                : "No disconnected associations"
          }
          icon={affected ? CircleAlert : ShieldCheck}
          href="#repositories"
          warning={!!affected}
        />
      </div>

      {repositoriesProblem ? <ProblemNote problem={repositoriesProblem} /> : null}
      {affected !== undefined && affected > 0 ? (
        <Alert className="border-warning/30 bg-warning/5" role="status">
          <CircleAlert className="text-warning" aria-hidden="true" />
          <AlertTitle>Repository access needs attention</AlertTitle>
          <AlertDescription>
            {affected} repository {affected === 1 ? "association is" : "associations are"}{" "}
            inaccessible or disconnected. <a href="#repositories">Review repositories</a>.
          </AlertDescription>
        </Alert>
      ) : null}

      {needsRepository || needsTeammate ? (
        <Card className="border-primary/20 bg-accent/35 shadow-none">
          <CardHeader>
            <div className="flex items-center gap-2">
              <span className="grid size-6 place-items-center rounded-md bg-primary/10">
                <Check className="size-3.5 text-primary" aria-hidden="true" />
              </span>
              <CardTitle role="heading" aria-level={2}>
                Make this workspace yours
              </CardTitle>
            </div>
            <p className="mt-1 text-xs text-muted-foreground">
              A few connections bring the full picture into focus.
            </p>
          </CardHeader>
          <CardContent className="grid gap-3 sm:grid-cols-2">
            {needsRepository ? (
              <a
                href="#repositories"
                className="flex items-center gap-3 rounded-lg border bg-card/80 p-4 transition-colors hover:bg-card"
              >
                <FolderGit2 className="size-4 text-primary" aria-hidden="true" />
                <span className="min-w-0 flex-1">
                  <span className="block text-xs font-medium">Connect a repository</span>
                  <span className="mt-1 block text-[11px] text-muted-foreground">
                    Give your workspace something to watch.
                  </span>
                </span>
                <ArrowRight className="size-3.5 text-muted-foreground" aria-hidden="true" />
              </a>
            ) : null}
            {needsTeammate ? (
              <a
                href="#members"
                className="flex items-center gap-3 rounded-lg border bg-card/80 p-4 transition-colors hover:bg-card"
              >
                <Users className="size-4 text-primary" aria-hidden="true" />
                <span className="min-w-0 flex-1">
                  <span className="block text-xs font-medium">Bring your team</span>
                  <span className="mt-1 block text-[11px] text-muted-foreground">
                    Add a teammate who has signed in once.
                  </span>
                </span>
                <ArrowRight className="size-3.5 text-muted-foreground" aria-hidden="true" />
              </a>
            ) : null}
          </CardContent>
        </Card>
      ) : null}

      <div className="grid items-start gap-6 xl:grid-cols-[minmax(0,1fr)_280px]">
        <Card className="min-w-0 shadow-xs">
          <CardHeader className="border-b">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <CardTitle role="heading" aria-level={2} className="flex items-center gap-2">
                <Activity className="size-4 text-muted-foreground" aria-hidden="true" />
                Recent activity
              </CardTitle>
              <Badge>Workspace audit log</Badge>
            </div>
            <p className="mt-1 text-xs text-muted-foreground">
              A record of what changed, and who changed it.
            </p>
          </CardHeader>
          <CardContent>
            {audit._tag === "Initial" ? <LoadingState label="Loading activity…" /> : null}
            {auditProblem ? (
              <div className="space-y-3">
                <ProblemNote problem={auditProblem} />
                <Button
                  variant="outline"
                  disabled={audit.waiting}
                  onClick={() => refreshAudit({ workspaceID })}
                >
                  Retry activity
                </Button>
              </div>
            ) : null}
            {auditValue ? (
              auditValue.events.length === 0 ? (
                <EmptyState title="A quiet start">
                  Repository connections and membership changes will appear here as your workspace
                  grows.
                </EmptyState>
              ) : (
                <ol className="divide-y divide-border">
                  {auditValue.events.map((event) => (
                    <li
                      key={event.id}
                      className="flex items-start justify-between gap-5 py-4 text-sm"
                    >
                      <div className="flex min-w-0 items-start gap-3">
                        <span
                          className="mt-1.5 size-1.5 shrink-0 rounded-full bg-primary/60"
                          aria-hidden="true"
                        />
                        <span className="text-xs leading-relaxed break-words">
                          {describeAuditEvent(event)}
                        </span>
                      </div>
                      <time
                        className="shrink-0 text-xs text-muted-foreground"
                        dateTime={event.created_at}
                      >
                        {formatTime(event.created_at)}
                      </time>
                    </li>
                  ))}
                </ol>
              )
            ) : null}
            {auditValue?.nextCursor ? (
              <div className="mt-4 flex justify-center border-t pt-4">
                <Button
                  variant="outline"
                  disabled={auditValue.loadingMore}
                  onClick={() => loadMore({ workspaceID })}
                >
                  {auditValue.loadingMore ? "Loading…" : "Load more activity"}
                </Button>
              </div>
            ) : null}
            {auditValue?.loadMoreError ? (
              <ProblemNote
                problem={describeProblem(auditValue.loadMoreError.code)}
                className="mt-3"
              />
            ) : null}
          </CardContent>
        </Card>
        <div className="grid gap-5">
          <Card className="shadow-xs">
            <CardHeader>
              <CardTitle role="heading" aria-level={2}>
                Workspace details
              </CardTitle>
            </CardHeader>
            <CardContent>
              <dl className="grid gap-4 text-xs">
                <div className="flex justify-between gap-3">
                  <dt className="text-muted-foreground">Your role</dt>
                  <dd className="capitalize">{value.role}</dd>
                </div>
                <div className="flex items-start justify-between gap-3">
                  <dt className="text-muted-foreground">Owner</dt>
                  <dd className="min-w-0 text-right">
                    <span className="block break-words">{value.owner.name}</span>
                    <span className="mt-1 block break-all text-muted-foreground">
                      @{value.owner.login}
                    </span>
                  </dd>
                </div>
              </dl>
              <Button asChild variant="outline" className="mt-5 w-full">
                <a href="#settings">
                  Workspace settings
                  <ArrowUpRight className="size-3" aria-hidden="true" />
                </a>
              </Button>
            </CardContent>
          </Card>
          <div className="rounded-xl border border-dashed p-5">
            <p className="eyebrow mb-2">From noise to context</p>
            <p className="text-xs leading-relaxed text-muted-foreground">
              Bring monitoring events together, follow incident timelines, and investigate with
              repository context.
            </p>
            <a
              href="#integrations"
              className="mt-4 inline-flex items-center gap-1.5 text-xs font-medium text-primary"
            >
              Explore integrations
              <ArrowRight className="size-3" aria-hidden="true" />
            </a>
          </div>
        </div>
      </div>
    </section>
  );
}
