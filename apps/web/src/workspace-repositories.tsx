import { RepositoryAnalysis } from "./repository-analysis.tsx";
import { useRef, useState } from "react";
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
import { Badge, ProblemNote, field, muted, resultValue } from "./ui.tsx";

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
        <button
          type="button"
          className="button mt-3"
          disabled={repositories.waiting}
          onClick={refreshRepositories}
        >
          Retry
        </button>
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
    <section aria-labelledby="repositories-title">
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div>
          <p className="eyebrow mb-2">REPOSITORIES</p>
          <h2 id="repositories-title" className="workspace-title text-4xl">
            Connected repositories
          </h2>
        </div>
        <button
          type="button"
          className="button"
          disabled={repositories.waiting}
          onClick={refreshRepositories}
        >
          {repositories.waiting ? "Refreshing…" : "Refresh"}
        </button>
      </div>
      <p className={`mt-3 max-w-2xl text-sm ${muted}`}>
        Connecting a repository does not grant anyone GitHub access and does not start any work.
      </p>
      {repositories.value.length > 8 ? (
        <label className="mt-5 block max-w-sm text-sm">
          <span className="sr-only">Filter connected repositories</span>
          <input
            type="search"
            className={`${field} w-full`}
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
        <ul className="repository-list mt-5">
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
  const [confirming, setConfirming] = useState(false);
  const disconnectButton = useRef<HTMLButtonElement>(null);
  const cancelConfirm = () => {
    setConfirming(false);
    requestAnimationFrame(() => disconnectButton.current?.focus());
  };
  const pending = row?.status === "pending";
  return (
    <li>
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
            <button
              type="button"
              className="button"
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
            </button>
          ) : null}
          {confirming ? (
            <>
              <button
                type="button"
                className="button button-danger"
                disabled={pending}
                onClick={() => {
                  cancelConfirm();
                  onMutate({
                    workspaceID,
                    repositoryID: repository.id,
                    installationID: repository.installation_id,
                    connected: false,
                  });
                }}
              >
                Confirm disconnect
              </button>
              <button type="button" className="button" autoFocus onClick={cancelConfirm}>
                Cancel
              </button>
            </>
          ) : (
            <button
              ref={disconnectButton}
              type="button"
              className="button button-danger"
              disabled={pending}
              onClick={() => setConfirming(true)}
            >
              Disconnect
            </button>
          )}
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
    <div className="github-picker mt-10">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h3 className="text-2xl">Add from GitHub</h3>
          <p className={`mt-2 text-sm ${muted}`}>
            Only repositories visible to your GitHub account and this installation appear here.
          </p>
        </div>
        <a
          className="button inline-block"
          href="/api/auth/github/install"
          target="_blank"
          rel="noopener noreferrer"
        >
          Install / configure GitHub App ↗
        </a>
      </div>
      <div className="my-5 flex flex-wrap items-center gap-3">
        {installations._tag === "Success" && installations.value.length > 1 ? (
          <label className="text-sm">
            Installation
            <select
              className={`${field} ml-2`}
              value={activeInstallation ?? ""}
              onChange={(event) => selectInstallation(Number(event.target.value))}
            >
              {installations.value.map((installation) => (
                <option key={installation.id} value={installation.id}>
                  {installation.account.login}
                </option>
              ))}
            </select>
          </label>
        ) : installations._tag === "Success" && installations.value[0] ? (
          <p className="text-sm">
            Installation <span className="font-medium">{installations.value[0].account.login}</span>
          </p>
        ) : null}
        <button
          type="button"
          className="button"
          disabled={installations.waiting}
          onClick={refreshInstallations}
        >
          {installations.waiting ? "Refreshing…" : "Refresh GitHub"}
        </button>
      </div>
      {installations._tag === "Initial" ? <p role="status">Loading GitHub installations…</p> : null}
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
    </div>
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
        <button
          type="button"
          className="button mt-3"
          disabled={repositories.waiting}
          onClick={refresh}
        >
          Retry GitHub repositories
        </button>
      </div>
    );
  }
  return (
    <div>
      <div className="mb-3 flex flex-wrap items-center justify-between gap-3">
        {repositories.value.length > 8 ? (
          <label className="text-sm">
            <span className="sr-only">Search GitHub repositories</span>
            <input
              type="search"
              className={`${field} w-64 max-w-full`}
              placeholder="Search GitHub repositories"
              value={query}
              onChange={(event) => setQuery(event.target.value)}
            />
          </label>
        ) : (
          <span />
        )}
        <button type="button" className="button" disabled={repositories.waiting} onClick={refresh}>
          {repositories.waiting ? "Refreshing…" : "Refresh repositories"}
        </button>
      </div>
      {available.length === 0 ? (
        <p className={`text-sm ${muted}`}>
          {repositories.value.length === 0
            ? "No accessible repositories in this installation."
            : "Every accessible repository is already connected or no repository matches the search."}
        </p>
      ) : (
        <ul className="repository-list compact">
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
    <li>
      <div>
        <span className="font-medium break-all">{repository.full_name}</span>
        <span className={`ml-3 text-xs ${muted}`}>{repository.private ? "PRIVATE" : "PUBLIC"}</span>
        {row?.status === "failed" ? (
          <ProblemNote problem={describeProblem(row.code)} className="mt-2" />
        ) : null}
      </div>
      <button
        type="button"
        className="button"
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
      </button>
    </li>
  );
}
