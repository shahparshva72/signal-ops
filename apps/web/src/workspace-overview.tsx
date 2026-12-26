import { useAtomRefresh, useAtomSet, useAtomValue } from "@effect/atom-react";
import { describeProblem, resultProblem } from "./auth-messages.ts";
import { can } from "./workspace-permissions.ts";
import { describeAuditEvent } from "./audit-events.ts";
import {
  loadMoreAuditAtom,
  workspaceAuditFor,
  workspaceDetailFor,
  workspaceDetailViewFor,
  workspaceMembersFor,
  workspaceRepositoriesFor,
} from "./workspace-atoms.ts";
import { ProblemNote, formatTime, muted, resultValue } from "./ui.tsx";

export function WorkspaceOverview({ workspaceID }: { workspaceID: string }) {
  const detail = useAtomValue(workspaceDetailViewFor(workspaceID));
  const members = useAtomValue(workspaceMembersFor(workspaceID));
  const repositories = useAtomValue(workspaceRepositoriesFor(workspaceID));
  const audit = useAtomValue(workspaceAuditFor(workspaceID));
  const refreshDetail = useAtomRefresh(workspaceDetailFor(workspaceID));
  const loadMore = useAtomSet(loadMoreAuditAtom);

  if (detail._tag === "Initial") return <p role="status">Loading workspace…</p>;
  if (detail._tag === "Failure") {
    return (
      <div>
        <ProblemNote
          problem={
            resultProblem(detail) ?? {
              message: "Workspace details could not be loaded.",
              reauthorize: false,
            }
          }
        />
        <button
          type="button"
          className="button mt-3"
          disabled={detail.waiting}
          onClick={refreshDetail}
        >
          Retry
        </button>
      </div>
    );
  }

  const value = detail.value;
  const repositoryList = resultValue(repositories) ?? [];
  const memberList = resultValue(members) ?? [];
  const affected = repositoryList.filter((repository) => repository.status !== "active").length;
  const needsRepository = repositories._tag === "Success" && repositoryList.length === 0;
  const needsTeammate =
    members._tag === "Success" && memberList.length <= 1 && can(value.role, "addMember");
  const auditValue = resultValue(audit);

  return (
    <section aria-labelledby="overview-title">
      <p className="eyebrow mb-2">OVERVIEW</p>
      <h2 id="overview-title" className="workspace-title text-5xl">
        {value.name}
      </h2>
      {value.description ? (
        <p className="mt-4 max-w-3xl whitespace-pre-line text-lg">{value.description}</p>
      ) : null}
      <p className={`mt-5 text-sm ${muted}`}>
        {value.repository_count} connected{" "}
        {value.repository_count === 1 ? "repository" : "repositories"} · {value.member_count}{" "}
        {value.member_count === 1 ? "member" : "members"} · your role {value.role} · owner{" "}
        {value.owner.name} @{value.owner.login}
      </p>
      {affected > 0 ? (
        <p className="notice mt-5" role="status">
          {affected} repository {affected === 1 ? "association is" : "associations are"}{" "}
          inaccessible or disconnected.{" "}
          <a className="underline" href="#repositories">
            Review repositories
          </a>
          .
        </p>
      ) : null}
      {needsRepository || needsTeammate ? (
        <div className="onboarding mt-7">
          <h3 className="text-xl">Start here</h3>
          <ol className="mt-3 grid gap-2 text-sm">
            {needsRepository ? (
              <li>
                <a className="underline" href="#repositories">
                  Connect a repository
                </a>{" "}
                so this workspace has something to watch.
              </li>
            ) : null}
            {needsTeammate ? (
              <li>
                <a className="underline" href="#members">
                  Add a teammate
                </a>{" "}
                who has signed in to SignalOps once.
              </li>
            ) : null}
          </ol>
        </div>
      ) : null}
      <div className="mt-9">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h3 className="text-xl">Recent activity</h3>
          {auditValue?.nextCursor ? (
            <button
              type="button"
              className="button"
              disabled={auditValue.loadingMore}
              onClick={() => loadMore({ workspaceID })}
            >
              {auditValue.loadingMore ? "Loading…" : "Load more"}
            </button>
          ) : null}
        </div>
        {audit._tag === "Initial" ? (
          <p role="status" className="mt-4">
            Loading activity…
          </p>
        ) : null}
        {audit._tag === "Failure" ? (
          <ProblemNote
            problem={
              resultProblem(audit) ?? {
                message: "Activity could not be loaded.",
                reauthorize: false,
              }
            }
            className="mt-4"
          />
        ) : null}
        {auditValue ? (
          auditValue.events.length === 0 ? (
            <p className={`mt-4 text-sm ${muted}`}>
              No activity yet. Connected repositories and membership changes will appear here.
            </p>
          ) : (
            <ol className="activity-list mt-4">
              {auditValue.events.map((event) => (
                <li key={event.id}>
                  <span>{describeAuditEvent(event)}</span>
                  <time dateTime={event.created_at}>{formatTime(event.created_at)}</time>
                </li>
              ))}
            </ol>
          )
        ) : null}
        {auditValue?.loadMoreError ? (
          <ProblemNote problem={describeProblem(auditValue.loadMoreError.code)} className="mt-3" />
        ) : null}
      </div>
    </section>
  );
}
