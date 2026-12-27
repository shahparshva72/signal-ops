import { IncidentBoard } from "./incident-board.tsx";
import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import type { ReactNode } from "react";
import { useAtomRefresh, useAtomSet, useAtomValue } from "@effect/atom-react";
import { logoutAtom } from "./auth-atoms.ts";
import type { Session } from "./auth-api.ts";
import { resultProblem } from "./auth-messages.ts";
import { AccountSettings } from "./account-settings.tsx";
import { WorkspaceSignals } from "./workspace-signals.tsx";
import { WorkspaceMembers } from "./workspace-members.tsx";
import { WorkspaceOverview } from "./workspace-overview.tsx";
import { WorkspaceRepositories } from "./workspace-repositories.tsx";
import { WorkspaceSettings } from "./workspace-settings.tsx";
import {
  activeWorkspaceAtom,
  createWorkspaceAtom,
  switchWorkspaceAtom,
  workspaceListViewAtom,
  workspacesAtom,
} from "./workspace-atoms.ts";
import type { WorkspaceList } from "./workspace-api.ts";
import { ProblemNote, field, muted, resultValue } from "./ui.tsx";

type Section =
  | "integrations"
  | "overview"
  | "incidents"
  | "signals"
  | "repositories"
  | "members"
  | "settings"
  | "account";
const sections: ReadonlyArray<[Section, string]> = [
  ["overview", "Overview"],
  ["integrations", "Integrations"],
  ["incidents", "Incidents"],
  ["signals", "Signals"],
  ["repositories", "Repositories"],
  ["members", "Members"],
  ["settings", "Settings"],
  ["account", "Account"],
];

const subscribeHash = (notify: () => void) => {
  window.addEventListener("hashchange", notify);
  return () => window.removeEventListener("hashchange", notify);
};
const readHash = (): Section => {
  const hash = window.location.hash.replace(/^#/, "");
  return sections.some(([section]) => section === hash) ? (hash as Section) : "overview";
};
const useSection = () => useSyncExternalStore(subscribeHash, readHash, () => "overview" as const);

export function WorkspaceShell({ user }: { user: Session["user"] }) {
  const section = useSection();
  const workspaces = useAtomValue(workspaceListViewAtom);
  const refreshWorkspaces = useAtomRefresh(workspacesAtom);
  const active = resultValue(useAtomValue(activeWorkspaceAtom)) ?? null;
  const logout = useAtomSet(logoutAtom);
  const logoutResult = useAtomValue(logoutAtom);
  const logoutProblem = resultProblem(logoutResult);

  let body: ReactNode;
  if (workspaces._tag === "Initial") {
    body = <p role="status">Loading workspaces…</p>;
  } else if (workspaces._tag === "Failure") {
    body = (
      <div>
        <ProblemNote
          problem={
            resultProblem(workspaces) ?? {
              message: "Workspaces could not be loaded.",
              reauthorize: false,
            }
          }
        />
        <button
          type="button"
          className="button mt-3"
          disabled={workspaces.waiting}
          onClick={refreshWorkspaces}
        >
          {workspaces.waiting ? "Retrying…" : "Retry workspaces"}
        </button>
      </div>
    );
  } else if (
    workspaces.value === null ||
    workspaces.value.workspaces.length === 0 ||
    active === null
  ) {
    body =
      section === "account" ? (
        <>
          <nav aria-label="Account sections" className="workspace-nav">
            <a href="#overview" className="workspace-nav-link">
              Create workspace
            </a>
            <a href="#account" aria-current="page" className="workspace-nav-link">
              Account
            </a>
          </nav>
          <div className="min-w-0">
            <AccountSettings />
          </div>
        </>
      ) : (
        <NoWorkspaces />
      );
  } else {
    body = (
      <>
        <nav aria-label="Workspace sections" className="workspace-nav">
          {sections.map(([id, label]) => (
            <a
              key={id}
              href={`#${id}`}
              aria-current={section === id ? "page" : undefined}
              className="workspace-nav-link"
            >
              {label}
            </a>
          ))}
        </nav>
        <div key={active} className="min-w-0">
          {section === "overview" ? <WorkspaceOverview workspaceID={active} /> : null}
          {section === "integrations" ? (
            <WorkspaceSignals
              key={"integrations-" + active}
              workspaceID={active}
              userID={user.id}
              integrations
            />
          ) : null}
          {section === "incidents" ? <IncidentBoard ws={active} user={user.id} /> : null}
          {section === "signals" ? (
            <WorkspaceSignals key={active} workspaceID={active} userID={user.id} />
          ) : null}
          {section === "repositories" ? <WorkspaceRepositories workspaceID={active} /> : null}
          {section === "members" ? <WorkspaceMembers workspaceID={active} /> : null}
          {section === "settings" ? <WorkspaceSettings workspaceID={active} /> : null}
          {section === "account" ? <AccountSettings /> : null}
        </div>
      </>
    );
  }

  return (
    <section className="status-panel workspace-panel mb-8" aria-label="Workspace control room">
      <div className="workspace-topline">
        {workspaces._tag === "Success" &&
        workspaces.value !== null &&
        workspaces.value.workspaces.length > 0 ? (
          <WorkspaceSwitcher list={workspaces.value} activeID={active} />
        ) : (
          <span className="eyebrow">WORKSPACES</span>
        )}
        <div className="flex flex-wrap items-center gap-3 text-sm">
          <span className={muted}>@{user.login}</span>
          <button
            type="button"
            className="button"
            disabled={logoutResult.waiting}
            onClick={() => logout()}
          >
            {logoutResult.waiting ? "Signing out…" : "Sign out"}
          </button>
        </div>
      </div>
      {logoutProblem && !logoutResult.waiting ? (
        <ProblemNote problem={logoutProblem} className="mb-3" />
      ) : null}
      <div className="workspace-content">{body}</div>
    </section>
  );
}

function WorkspaceSwitcher({ list, activeID }: { list: WorkspaceList; activeID: string | null }) {
  const [open, setOpen] = useState(false);
  const rootRef = useRef<HTMLDivElement>(null);
  const buttonRef = useRef<HTMLButtonElement>(null);
  const switchWorkspace = useAtomSet(switchWorkspaceAtom);
  const switchResult = useAtomValue(switchWorkspaceAtom);
  const activeWorkspace = list.workspaces.find((workspace) => workspace.id === activeID);
  const problem = resultProblem(switchResult);

  useEffect(() => {
    if (!open) return;
    const onPointerDown = (event: PointerEvent) => {
      if (!rootRef.current?.contains(event.target as Node)) setOpen(false);
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      setOpen(false);
      buttonRef.current?.focus();
    };
    document.addEventListener("pointerdown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [open]);

  return (
    <div ref={rootRef} className="workspace-switcher">
      <button
        ref={buttonRef}
        type="button"
        className="button workspace-switcher-button"
        aria-expanded={open}
        aria-haspopup="true"
        onClick={() => setOpen((value) => !value)}
      >
        <span className="max-w-52 truncate">{activeWorkspace?.name ?? "Choose workspace"}</span>
        {activeWorkspace ? <span className="eyebrow">{activeWorkspace.role}</span> : null}
        <span aria-hidden="true">⌄</span>
      </button>
      {switchResult.waiting ? (
        <span role="status" className={`text-xs ${muted}`}>
          Switching…
        </span>
      ) : null}
      {problem && !switchResult.waiting ? <ProblemNote problem={problem} className="mt-2" /> : null}
      {open ? (
        <div className="switcher-menu" role="group" aria-label="Choose workspace">
          {list.workspaces.map((workspace) => (
            <button
              key={workspace.id}
              type="button"
              className="switcher-item"
              aria-current={workspace.id === activeID ? "true" : undefined}
              onClick={() => {
                setOpen(false);
                if (workspace.id !== activeID) switchWorkspace({ workspaceID: workspace.id });
              }}
            >
              <span className="font-medium">{workspace.name}</span>
              <span className={`text-xs ${muted}`}>{workspace.role}</span>
            </button>
          ))}
          <div className="border-t border-emerald-950/15 pt-3">
            <CreateWorkspaceForm compact onCreated={() => setOpen(false)} />
          </div>
        </div>
      ) : null}
    </div>
  );
}

export function CreateWorkspaceForm({
  compact = false,
  onCreated,
}: {
  compact?: boolean;
  onCreated?: () => void;
}) {
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const create = useAtomSet(createWorkspaceAtom, { mode: "promiseExit" });
  const result = useAtomValue(createWorkspaceAtom);
  const problem = resultProblem(result);

  return (
    <form
      className={compact ? "grid gap-2" : "grid max-w-xl gap-3"}
      onSubmit={(event) => {
        event.preventDefault();
        if (name.trim() === "") return;
        void create({ name: name.trim(), description: description.trim() }).then((exit) => {
          if (exit._tag !== "Success") return;
          setName("");
          setDescription("");
          onCreated?.();
        });
      }}
    >
      <label className="grid gap-1 text-sm">
        Workspace name
        <input
          className={field}
          value={name}
          onChange={(event) => setName(event.target.value)}
          maxLength={80}
          required
        />
      </label>
      <label className="grid gap-1 text-sm">
        Description <span className={`text-xs ${muted}`}>optional</span>
        <textarea
          className={field}
          value={description}
          onChange={(event) => setDescription(event.target.value)}
          maxLength={500}
          rows={compact ? 2 : 3}
        />
      </label>
      <div>
        <button
          type="submit"
          className="button button-primary"
          disabled={result.waiting || name.trim() === ""}
        >
          {result.waiting ? "Creating…" : "Create workspace"}
        </button>
      </div>
      {problem && !result.waiting ? <ProblemNote problem={problem} /> : null}
    </form>
  );
}

function NoWorkspaces() {
  return (
    <div className="py-8">
      <p className="eyebrow mb-3">NO WORKSPACE YET</p>
      <h2 className="workspace-title text-4xl">Create your first workspace.</h2>
      <p className={`my-4 max-w-xl ${muted}`}>
        A workspace holds connected repositories, members, and the history of what changed. Create
        one to begin.
      </p>
      <CreateWorkspaceForm />
      <p className={`mt-6 text-sm ${muted}`}>
        <a href="#account" className="underline">
          Manage your sessions
        </a>
      </p>
    </div>
  );
}
