import { useEffect, useState } from "react";
import { useAtom, useAtomRefresh, useAtomSet, useAtomValue } from "@effect/atom-react";
import { Option } from "effect";
import { AsyncResult } from "effect/reactivity";
import type { Repository, Session } from "./auth-api.ts";
import {
  activeInstallationAtom,
  authConfigAtom,
  installationsAtom,
  logoutAllAtom,
  logoutAtom,
  repositoriesAtom,
  repositoryRowsAtom,
  revokeSessionAtom,
  selectedInstallationAtom,
  sessionAtom,
  sessionsAtom,
  toggleRepositoryAtom,
} from "./auth-atoms.ts";
import type { RepositoryRow } from "./auth-atoms.ts";
import { describeProblem, resultProblem } from "./auth-messages.ts";
import type { Problem } from "./auth-messages.ts";

const signInPath = "/api/auth/github/start";
const muted = "text-emerald-950/75";

function ProblemNote({ problem, className = "" }: { problem: Problem; className?: string }) {
  return (
    <p role="alert" className={`problem ${className}`}>
      {problem.message}
      {problem.reauthorize ? (
        <>
          {" "}
          <a className="underline" href={signInPath}>
            Sign in again
          </a>
        </>
      ) : null}
    </p>
  );
}

export function AuthPanel() {
  const session = useAtomValue(sessionAtom);
  const refresh = useAtomRefresh(sessionAtom);

  // Only the very first check replaces the panel. Later refreshes keep the
  // current view mounted so lists, filters and disclosures stay put.
  if (session._tag === "Initial")
    return (
      <section className="status-panel mb-8" role="status">
        Checking your session…
      </section>
    );
  if (session._tag === "Failure")
    return (
      <section className="status-panel mb-8">
        <h2 className="text-2xl">Session unavailable</h2>
        <p className="my-4">
          We could not verify your session. Your private data has not been loaded.
        </p>
        <button type="button" className="button" disabled={session.waiting} onClick={refresh}>
          {session.waiting ? "Checking…" : "Try again"}
        </button>
      </section>
    );
  if (session.value === null) return <SignIn />;
  return <Workspace user={session.value.user} />;
}

function SignIn() {
  const config = useAtomValue(authConfigAtom);
  const retryConfig = useAtomRefresh(authConfigAtom);
  // Read the failure flag once, then drop it from the address bar so a reload
  // or a shared link does not show a stale error.
  const [failed] = useState(() => new URLSearchParams(window.location.search).has("auth_error"));
  useEffect(() => {
    const url = new URL(window.location.href);
    if (!url.searchParams.has("auth_error")) return;
    url.searchParams.delete("auth_error");
    window.history.replaceState(null, "", url);
  }, []);

  return (
    <section className="status-panel mb-8" aria-labelledby="login-title">
      <p className="eyebrow mb-3">YOUR WORKSPACE / GITHUB</p>
      <h2 id="login-title" className="text-3xl">
        Connect the source.
      </h2>
      <p className={`mt-3 mb-6 max-w-2xl ${muted}`}>
        Sign in with GitHub, install SignalOps on the repositories you choose, and select what
        belongs in your workspace.
      </p>
      {failed ? (
        <p role="alert" className="problem mb-4">
          Sign-in was not completed. Try again or ask your administrator to check your access.
        </p>
      ) : null}
      {config._tag === "Success" ? (
        config.value.enabled ? (
          <a className="button button-primary inline-block" href={signInPath}>
            Continue with GitHub ↗
          </a>
        ) : (
          <p className="text-sm">
            GitHub authentication is not configured. Ask your administrator to configure the GitHub
            App and allowed users.
          </p>
        )
      ) : config._tag === "Failure" ? (
        <button type="button" className="button" disabled={config.waiting} onClick={retryConfig}>
          Retry authentication configuration
        </button>
      ) : (
        <p role="status">Loading sign-in configuration…</p>
      )}
      <p className={`mt-5 text-xs ${muted}`}>
        No passwords. No broad repository scopes. Your GitHub credentials stay on the server.
      </p>
    </section>
  );
}

function Workspace({ user }: { user: Session["user"] }) {
  const logout = useAtomSet(logoutAtom);
  const logoutResult = useAtomValue(logoutAtom);
  const logoutProblem = resultProblem(logoutResult);

  return (
    <section className="status-panel mb-8" aria-labelledby="workspace-title">
      <div className="flex flex-wrap items-center justify-between gap-5 border-b border-emerald-950/15 pb-6">
        <div>
          <p className="eyebrow mb-2">YOUR WORKSPACE</p>
          <h2 id="workspace-title" className="text-2xl">
            {user.name}
          </h2>
          <p className={`mt-1 text-sm ${muted}`}>@{user.login}</p>
        </div>
        <div className="text-right">
          <button
            type="button"
            className="button"
            disabled={logoutResult.waiting}
            onClick={() => logout()}
          >
            {logoutResult.waiting ? "Signing out…" : "Sign out"}
          </button>
          {logoutProblem && !logoutResult.waiting ? (
            <ProblemNote problem={logoutProblem} className="mt-2" />
          ) : null}
        </div>
      </div>
      <RepositorySelection />
      <SessionManagement />
    </section>
  );
}

function RepositorySelection() {
  const installations = useAtomValue(installationsAtom);
  const repositories = useAtomValue(repositoriesAtom);
  const activeInstallation = Option.getOrUndefined(
    AsyncResult.value(useAtomValue(activeInstallationAtom)),
  );
  const selectInstallation = useAtomSet(selectedInstallationAtom);
  const [rows, setRows] = useAtom(repositoryRowsAtom);
  const toggle = useAtomSet(toggleRepositoryAtom);
  const refreshInstallations = useAtomRefresh(installationsAtom);
  const refreshRepositories = useAtomRefresh(repositoriesAtom);
  const refreshing = installations.waiting || repositories.waiting;
  const installationsProblem = resultProblem(installations);
  const repositoriesProblem = resultProblem(repositories);

  const refresh = () => {
    // Fresh data replaces settled optimistic rows; in-flight ones stay so
    // their outcome still lands on the right repository.
    setRows(new Map([...rows].filter(([, row]) => row.status === "pending")));
    refreshInstallations();
    refreshRepositories();
  };

  return (
    <div className="py-7">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h3 className="text-xl">Repository connections</h3>
          <p className={`mt-2 text-sm ${muted}`}>
            Only repositories accessible to both your GitHub account and this app appear here.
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
            Account{" "}
            <select
              className="ml-2 rounded border border-emerald-950/30 bg-transparent p-2"
              value={activeInstallation}
              onChange={(event) => selectInstallation(Number(event.target.value))}
            >
              {installations.value.map((item) => (
                <option key={item.id} value={item.id}>
                  {item.account.login}
                </option>
              ))}
            </select>
          </label>
        ) : installations._tag === "Success" && installations.value[0] ? (
          <p className="text-sm">
            Account <span className="ml-2 font-medium">{installations.value[0].account.login}</span>
          </p>
        ) : null}
        <button type="button" className="button" disabled={refreshing} onClick={refresh}>
          {refreshing ? "Refreshing…" : "Refresh connections"}
        </button>
      </div>
      {installations._tag === "Initial" ? (
        <p role="status">Loading GitHub installations…</p>
      ) : installationsProblem ? (
        <ProblemNote problem={installationsProblem} />
      ) : installations._tag === "Success" && installations.value.length === 0 ? (
        <p className={`text-sm ${muted}`}>
          No installations yet. Install the GitHub App, choose “Only select repositories”, then come
          back to this tab. Organization installations may require owner approval.
        </p>
      ) : repositories._tag === "Initial" ? (
        <p role="status">Loading repositories…</p>
      ) : repositoriesProblem ? (
        <ProblemNote problem={repositoriesProblem} />
      ) : repositories._tag === "Success" && repositories.value.length === 0 ? (
        <p>No accessible repositories in this installation.</p>
      ) : repositories._tag === "Success" ? (
        <RepositoryList repositories={repositories.value} rows={rows} onToggle={toggle} />
      ) : null}
      <p className={`mt-4 text-xs ${muted}`}>
        Selection saves your workspace preference; it does not start background investigations or
        grant additional GitHub permissions.
      </p>
    </div>
  );
}

const filterThreshold = 8;

function RepositoryList({
  repositories,
  rows,
  onToggle,
}: {
  repositories: ReadonlyArray<Repository>;
  rows: ReadonlyMap<number, RepositoryRow>;
  onToggle: (toggle: { id: number; installationID: number; selected: boolean }) => void;
}) {
  const [query, setQuery] = useState("");
  const isSelected = (repo: Repository) => rows.get(repo.id)?.selected ?? repo.selected;
  const selectedCount = repositories.filter(isSelected).length;
  const needle = query.trim().toLowerCase();
  // Order by the saved selection, not the optimistic one, so a row does not
  // jump away from the pointer the moment it is toggled.
  const visible = repositories
    .toSorted((a, b) => Number(b.selected) - Number(a.selected))
    .filter((repo) => repo.full_name.toLowerCase().includes(needle));

  return (
    <>
      <div className="mb-3 flex flex-wrap items-center justify-between gap-3">
        <p className="text-sm" role="status">
          {selectedCount} of {repositories.length} selected
        </p>
        {repositories.length > filterThreshold ? (
          <label className="text-sm">
            <span className="sr-only">Filter repositories</span>
            <input
              type="search"
              className="w-64 max-w-full rounded border border-emerald-950/30 bg-transparent p-2"
              placeholder="Filter repositories"
              value={query}
              onChange={(event) => setQuery(event.target.value)}
            />
          </label>
        ) : null}
      </div>
      {visible.length === 0 ? (
        <p className={`text-sm ${muted}`}>No repositories match “{query.trim()}”.</p>
      ) : (
        <ul className="divide-y divide-emerald-950/15 border-y border-emerald-950/15">
          {visible.map((repo) => {
            const row = rows.get(repo.id);
            const pending = row?.status === "pending";
            return (
              <li key={repo.id} className="py-4">
                <label className="flex cursor-pointer items-center justify-between gap-4">
                  <span>
                    <span className="font-medium break-all">{repo.full_name}</span>
                    <span className={`ml-3 text-xs ${muted}`}>
                      {repo.private ? "PRIVATE" : "PUBLIC"}
                    </span>
                  </span>
                  <span className="flex shrink-0 items-center gap-3 text-sm">
                    {pending ? (
                      <span role="status">Saving…</span>
                    ) : row?.status === "saved" ? (
                      <span role="status" className="saved-note">
                        Saved
                      </span>
                    ) : null}
                    <input
                      type="checkbox"
                      className="h-4 w-4 accent-emerald-900"
                      checked={isSelected(repo)}
                      disabled={pending}
                      aria-busy={pending}
                      onChange={(event) =>
                        onToggle({
                          id: repo.id,
                          installationID: repo.installation_id,
                          selected: event.target.checked,
                        })
                      }
                    />
                  </span>
                </label>
                {row?.status === "failed" ? (
                  <ProblemNote problem={describeProblem(row.code)} className="mt-2" />
                ) : null}
              </li>
            );
          })}
        </ul>
      )}
    </>
  );
}

const formatTime = (iso: string) =>
  new Date(iso).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });

function SessionManagement() {
  const sessions = useAtomValue(sessionsAtom);
  const refresh = useAtomRefresh(sessionsAtom);
  const revoke = useAtomSet(revokeSessionAtom);
  const revokeResult = useAtomValue(revokeSessionAtom);
  const logoutAll = useAtomSet(logoutAllAtom);
  const logoutAllResult = useAtomValue(logoutAllAtom);
  const [revoking, setRevoking] = useState<string | null>(null);
  const [confirming, setConfirming] = useState(false);
  const revokeProblem = resultProblem(revokeResult);
  const logoutAllProblem = resultProblem(logoutAllResult);

  return (
    <details className="border-t border-emerald-950/15 pt-5">
      <summary className="cursor-pointer font-medium">Session security</summary>
      <p className={`my-4 text-sm ${muted}`}>
        Sessions expire after inactivity and have a fixed maximum lifetime. Revoke access to a
        browser below.
      </p>
      {sessions._tag === "Success" ? (
        <ul className="mb-5 divide-y divide-emerald-950/15">
          {sessions.value.map((session) => (
            <li
              key={session.id}
              className="flex flex-wrap items-center justify-between gap-3 py-3 text-sm"
            >
              <span>
                <span className="font-medium">
                  {session.current ? "This browser" : "Another browser"}
                </span>
                <span className={`mt-1 block text-xs ${muted}`}>
                  Signed in{" "}
                  <time dateTime={session.created_at}>{formatTime(session.created_at)}</time>
                  {" · "}Last active{" "}
                  <time dateTime={session.last_seen_at}>{formatTime(session.last_seen_at)}</time>
                  {" · "}Expires{" "}
                  <time dateTime={session.expires_at}>{formatTime(session.expires_at)}</time>
                </span>
              </span>
              <button
                type="button"
                className="button button-danger"
                disabled={revokeResult.waiting}
                onClick={() => {
                  setRevoking(session.id);
                  revoke({ id: session.id, current: session.current });
                }}
              >
                {revokeResult.waiting && revoking === session.id ? "Revoking…" : "Revoke"}
              </button>
            </li>
          ))}
        </ul>
      ) : sessions._tag === "Failure" ? (
        <button type="button" className="button mb-4" disabled={sessions.waiting} onClick={refresh}>
          Retry loading sessions
        </button>
      ) : (
        <p className="mb-4" role="status">
          Loading sessions…
        </p>
      )}
      {revokeProblem && !revokeResult.waiting ? (
        <ProblemNote problem={revokeProblem} className="mb-4" />
      ) : null}
      {confirming ? (
        <div className="flex flex-wrap items-center gap-3 text-sm">
          <span>Sign out of every browser, including this one?</span>
          <button
            type="button"
            className="button button-danger"
            disabled={logoutAllResult.waiting}
            onClick={() => logoutAll()}
          >
            {logoutAllResult.waiting ? "Signing out…" : "Sign out everywhere"}
          </button>
          <button
            type="button"
            className="button"
            disabled={logoutAllResult.waiting}
            onClick={() => setConfirming(false)}
          >
            Cancel
          </button>
        </div>
      ) : (
        <button type="button" className="button button-danger" onClick={() => setConfirming(true)}>
          Sign out all browsers
        </button>
      )}
      {logoutAllProblem && !logoutAllResult.waiting ? (
        <ProblemNote problem={logoutAllProblem} className="mt-3" />
      ) : null}
    </details>
  );
}
