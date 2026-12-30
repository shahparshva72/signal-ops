import { RepositoryAnalysis } from "./repository-analysis.tsx";
import { useState } from "react";
import { useAtomRefresh, useAtomSet, useAtomValue } from "@effect/atom-react";
import { Option } from "effect";
import { AsyncResult } from "effect/reactivity";
import type { Repository as GitHubRepository } from "./auth-api.ts";
import { describeProblem, resultProblem } from "./auth-messages.ts";
import { can } from "./workspace-permissions.ts";
import {
  activeInstallationAtom,
  gitHubRepositoriesFor,
  installationsAtom,
  mutateRepositoryAtom,
  repositoryRowsFor,
  selectedInstallationAtom,
  workspaceDetailFor,
  workspaceRepositoriesFor,
} from "./workspace-atoms.ts";
import type { WorkspaceRepository } from "./workspace-api.ts";
import { Badge, PageHeader, ProblemNote, muted, resultValue } from "./ui.tsx";
import { ConfirmAction } from "./workspace-ui.tsx";
import { Button } from "./components/ui/button.tsx";
import { Card, CardContent, CardHeader, CardTitle } from "./components/ui/card.tsx";
import { Input } from "./components/ui/input.tsx";
import { NativeSelect } from "./components/ui/native-select.tsx";

const statusText = (status: WorkspaceRepository["status"]) =>
  status === "active"
    ? "Active"
    : status === "inaccessible"
      ? "Suspended on GitHub"
      : "Access removed";

export function WorkspaceRepositories({ workspaceID }: { workspaceID: string }) {
  const detail = useAtomValue(workspaceDetailFor(workspaceID));
  const repositories = useAtomValue(workspaceRepositoriesFor(workspaceID));
  const refreshRepositories = useAtomRefresh(workspaceRepositoriesFor(workspaceID));
  const rows = useAtomValue(repositoryRowsFor(workspaceID));
  const mutate = useAtomSet(mutateRepositoryAtom);
  const [query, setQuery] = useState("");

  if (detail._tag === "Initial" || repositories._tag === "Initial") {
    return <p role="status">Loading repositories…</p>;
  }
  if (detail._tag === "Failure")
    return (
      <ProblemNote
        problem={
          resultProblem(detail) ?? {
            message: "Workspace details could not be loaded.",
            reauthorize: false,
          }
        }
      />
    );
  if (repositories._tag === "Failure") {
    return (
      <div>
        <ProblemNote
          problem={
            resultProblem(repositories) ?? {
              message: "Repositories could not be loaded.",
              reauthorize: false,
            }
          }
        />
        <Button
          type="button"
          variant="outline"
          className="mt-3"
          disabled={repositories.waiting}
          onClick={refreshRepositories}
        >
          Retry
        </Button>
      </div>
    );
  }

  const role = detail.value.role;
  const manager = can(role, "manageRepositories");
  const needle = query.trim().toLowerCase();
  const visible = repositories.value
    .filter((repository) =>
      rows.get(repository.id)?.status === "pending" ? rows.get(repository.id)?.connected : true,
    )
    .filter((repository) => repository.full_name.toLowerCase().includes(needle));

  return (
    <section aria-labelledby="repositories-title" className="space-y-7">
      <PageHeader
        eyebrow="Repositories"
        title="Connected repositories"
        titleID="repositories-title"
        description="Connecting a repository does not grant anyone GitHub access and does not start any work."
        actions={
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={repositories.waiting}
            onClick={refreshRepositories}
          >
            {repositories.waiting ? "Refreshing…" : "Refresh"}
          </Button>
        }
      />
      {repositories.value.length > 8 ? (
        <label className="mt-5 block max-w-sm text-sm">
          <span className="sr-only">Filter connected repositories</span>
          <Input
            type="search"
            className="w-full"
            placeholder="Filter repositories"
            value={query}
            onChange={(event) => setQuery(event.target.value)}
          />
        </label>
      ) : null}
      {repositories.value.length === 0 ? (
        <p className={`mt-6 text-sm ${muted}`}>No repositories are connected yet.</p>
      ) : visible.length === 0 ? (
        <p className={`mt-6 text-sm ${muted}`}>No repositories match “{query.trim()}”.</p>
      ) : (
        <ul className="mt-0 divide-y divide-border rounded-xl border bg-card px-5 shadow-xs">
          {visible.map((repository) => (
            <ConnectedRepositoryRow
              key={repository.id}
              workspaceID={workspaceID}
              repository={repository}
              manager={manager}
              row={rows.get(repository.id)}
              onMutate={mutate}
            />
          ))}
        </ul>
      )}
      {manager ? <GitHubPicker workspaceID={workspaceID} connected={repositories.value} /> : null}
    </section>
  );
}

function ConnectedRepositoryRow({
  workspaceID,
  repository,
  manager,
  row,
  onMutate,
}: {
  workspaceID: string;
  repository: WorkspaceRepository;
  manager: boolean;
  row: { connected: boolean; status: "pending" | "saved" | "failed"; code?: string } | undefined;
  onMutate: (input: {
    workspaceID: string;
    repositoryID: number;
    installationID: number;
    connected: boolean;
    reconnect?: boolean;
  }) => void;
}) {
  const pending = row?.status === "pending";
  return (
    <li className="flex flex-col justify-between gap-4 py-5 sm:flex-row sm:items-start">
      <div className="min-w-0">
        <div className="flex flex-wrap items-center gap-3">
          <span className="font-medium break-all">{repository.full_name}</span>
          <Badge tone={repository.private ? "warning" : "neutral"}>
            {repository.private ? "PRIVATE" : "PUBLIC"}
          </Badge>
          {repository.default_branch ? (
            <span className={`text-xs ${muted}`}>branch {repository.default_branch}</span>
          ) : null}
        </div>
        <p className={`mt-1 text-sm ${muted}`}>
          {pending
            ? row?.connected
              ? "Connecting…"
              : "Disconnecting…"
            : statusText(repository.status)}
          {row?.status === "saved" ? (
            <span role="status" className="saved-note">
              {" "}
              · Saved
            </span>
          ) : null}
        </p>
        {repository.status === "active" && !pending ? (
          <RepositoryAnalysis
            workspaceID={workspaceID}
            repositoryID={repository.id}
            manager={manager}
          />
        ) : null}
        {row?.status === "failed" ? (
          <ProblemNote problem={describeProblem(row.code)} className="mt-2" />
        ) : null}
      </div>
      {manager ? (
        <div className="flex shrink-0 flex-wrap items-center gap-2">
          {repository.status !== "active" ? (
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={pending}
              onClick={() =>
                onMutate({
                  workspaceID,
                  repositoryID: repository.id,
                  installationID: repository.installation_id,
                  connected: true,
                  reconnect: true,
                })
              }
            >
              Reconnect
            </Button>
          ) : null}
          <ConfirmAction
            trigger={
              <Button type="button" variant="destructive" size="sm" disabled={pending}>
                Disconnect
              </Button>
            }
            title={`Disconnect ${repository.full_name}?`}
            description="The workspace association is removed. The GitHub repository and installation are not changed."
            confirmLabel="Disconnect repository"
            busy={pending}
            onConfirm={() =>
              onMutate({
                workspaceID,
                repositoryID: repository.id,
                installationID: repository.installation_id,
                connected: false,
              })
            }
          />
        </div>
      ) : null}
    </li>
  );
}

function GitHubPicker({
  workspaceID,
  connected,
}: {
  workspaceID: string;
  connected: ReadonlyArray<WorkspaceRepository>;
}) {
  const installations = useAtomValue(installationsAtom);
  const activeInstallation = Option.getOrUndefined(
    AsyncResult.value(useAtomValue(activeInstallationAtom)),
  );
  const selectInstallation = useAtomSet(selectedInstallationAtom);
  const refreshInstallations = useAtomRefresh(installationsAtom);
  const installationsProblem = resultProblem(installations);

  return (
    <Card className="mt-10">
      <CardHeader>
        <div className="flex flex-wrap items-center justify-between gap-4">
          <div>
            <CardTitle role="heading" aria-level={3}>
              Add from GitHub
            </CardTitle>
            <p className={`mt-2 text-sm ${muted}`}>
              Only repositories visible to your GitHub account and this installation appear here.
            </p>
          </div>
          <Button asChild variant="outline" size="sm">
            <a href="/api/auth/github/install" target="_blank" rel="noopener noreferrer">
              Install / configure GitHub App ↗
            </a>
          </Button>
        </div>
      </CardHeader>
      <CardContent>
        <div className="my-5 flex flex-wrap items-center gap-3">
          {installations._tag === "Success" && installations.value.length > 1 ? (
            <label className="text-sm">
              Installation
              <NativeSelect
                className="ml-2"
                value={activeInstallation ?? ""}
                onChange={(event) => selectInstallation(Number(event.target.value))}
              >
                {installations.value.map((installation) => (
                  <option key={installation.id} value={installation.id}>
                    {installation.account.login}
                  </option>
                ))}
              </NativeSelect>
            </label>
          ) : installations._tag === "Success" && installations.value[0] ? (
            <p className="text-sm">
              Installation{" "}
              <span className="font-medium">{installations.value[0].account.login}</span>
            </p>
          ) : null}
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={installations.waiting}
            onClick={refreshInstallations}
          >
            {installations.waiting ? "Refreshing…" : "Refresh GitHub"}
          </Button>
        </div>
        {installations._tag === "Initial" ? (
          <p role="status">Loading GitHub installations…</p>
        ) : null}
        {installationsProblem ? <ProblemNote problem={installationsProblem} /> : null}
        {installations._tag === "Success" && installations.value.length === 0 ? (
          <p className={`text-sm ${muted}`}>
            No installations yet. Install the GitHub App, choose repositories, then return here.
          </p>
        ) : null}
        {activeInstallation !== undefined ? (
          <InstallationRepositories
            key={activeInstallation}
            workspaceID={workspaceID}
            installationID={activeInstallation}
            connected={connected}
          />
        ) : null}
      </CardContent>
    </Card>
  );
}

function InstallationRepositories({
  workspaceID,
  installationID,
  connected,
}: {
  workspaceID: string;
  installationID: number;
  connected: ReadonlyArray<WorkspaceRepository>;
}) {
  const repositories = useAtomValue(gitHubRepositoriesFor(installationID));
  const refresh = useAtomRefresh(gitHubRepositoriesFor(installationID));
  const rows = useAtomValue(repositoryRowsFor(workspaceID));
  const mutate = useAtomSet(mutateRepositoryAtom);
  const [query, setQuery] = useState("");
  const connectedIDs = new Set(connected.map((repository) => repository.id));
  const needle = query.trim().toLowerCase();
  const available = (resultValue(repositories) ?? []).filter(
    (repository) =>
      !connectedIDs.has(repository.id) && repository.full_name.toLowerCase().includes(needle),
  );

  if (repositories._tag === "Initial") return <p role="status">Loading GitHub repositories…</p>;
  if (repositories._tag === "Failure") {
    return (
      <div>
        <ProblemNote
          problem={
            resultProblem(repositories) ?? {
              message: "GitHub repositories could not be loaded.",
              reauthorize: false,
            }
          }
        />
        <Button
          type="button"
          variant="outline"
          className="mt-3"
          disabled={repositories.waiting}
          onClick={refresh}
        >
          Retry GitHub repositories
        </Button>
      </div>
    );
  }
  return (
    <div>
      <div className="mb-3 flex flex-wrap items-center justify-between gap-3">
        {repositories.value.length > 8 ? (
          <label className="text-sm">
            <span className="sr-only">Search GitHub repositories</span>
            <Input
              type="search"
              className="w-64 max-w-full"
              placeholder="Search GitHub repositories"
              value={query}
              onChange={(event) => setQuery(event.target.value)}
            />
          </label>
        ) : (
          <span />
        )}
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={repositories.waiting}
          onClick={refresh}
        >
          {repositories.waiting ? "Refreshing…" : "Refresh repositories"}
        </Button>
      </div>
      {available.length === 0 ? (
        <p className={`text-sm ${muted}`}>
          {repositories.value.length === 0
            ? "No accessible repositories in this installation."
            : "Every accessible repository is already connected or no repository matches the search."}
        </p>
      ) : (
        <ul className="divide-y divide-border rounded-xl border bg-card px-5 shadow-xs">
          {available.map((repository) => (
            <GitHubRepositoryRow
              key={repository.id}
              workspaceID={workspaceID}
              repository={repository}
              row={rows.get(repository.id)}
              onConnect={mutate}
            />
          ))}
        </ul>
      )}
    </div>
  );
}

function GitHubRepositoryRow({
  workspaceID,
  repository,
  row,
  onConnect,
}: {
  workspaceID: string;
  repository: GitHubRepository;
  row: { connected: boolean; status: "pending" | "saved" | "failed"; code?: string } | undefined;
  onConnect: (input: {
    workspaceID: string;
    repositoryID: number;
    installationID: number;
    connected: boolean;
  }) => void;
}) {
  const pending = row?.status === "pending";
  return (
    <li className="flex flex-col justify-between gap-3 py-3 sm:flex-row sm:items-center">
      <div>
        <span className="font-medium break-all">{repository.full_name}</span>
        <span className={`ml-3 text-xs ${muted}`}>{repository.private ? "PRIVATE" : "PUBLIC"}</span>
        {row?.status === "failed" ? (
          <ProblemNote problem={describeProblem(row.code)} className="mt-2" />
        ) : null}
      </div>
      <Button
        type="button"
        variant="outline"
        size="sm"
        disabled={pending}
        aria-busy={pending}
        onClick={() =>
          onConnect({
            workspaceID,
            repositoryID: repository.id,
            installationID: repository.installation_id,
            connected: true,
          })
        }
      >
        {pending
          ? "Connecting…"
          : row?.status === "saved" && row.connected
            ? "Connected"
            : "Connect"}
      </Button>
    </li>
  );
}
