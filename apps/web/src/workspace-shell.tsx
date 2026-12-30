import { lazy, Suspense, useRef, useState, useSyncExternalStore } from "react";
import type { ReactNode } from "react";
import { useAtomRefresh, useAtomSet, useAtomValue } from "@effect/atom-react";
import {
  Activity,
  ArrowUpRight,
  Check,
  ChevronsUpDown,
  CircleAlert,
  FolderGit2,
  LayoutDashboard,
  LogOut,
  Menu,
  Plus,
  Radio,
  Settings2,
  ShieldCheck,
  Users,
  Workflow,
} from "lucide-react";
import { logoutAtom } from "./auth-atoms.ts";
import type { Session } from "./auth-api.ts";
import { resultProblem } from "./auth-messages.ts";
import {
  activeWorkspaceAtom,
  createWorkspaceAtom,
  switchWorkspaceAtom,
  workspaceListViewAtom,
  workspacesAtom,
} from "./workspace-atoms.ts";
import type { WorkspaceList } from "./workspace-api.ts";
import { Badge, LoadingState, ProblemNote, fieldLabel, resultValue } from "./ui.tsx";
import { Brand, ThemeMenu } from "./app-chrome.tsx";
import { sections, sectionFromHash, type Section } from "./navigation.ts";
import { Button } from "./components/ui/button.tsx";
import { Input } from "./components/ui/input.tsx";
import { Textarea } from "./components/ui/textarea.tsx";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "./components/ui/dropdown-menu.tsx";

const loadAccountSettings = () =>
  import("./account-settings.tsx").then((module) => ({ default: module.AccountSettings }));
const loadWorkspaceSignals = () =>
  import("./workspace-signals.tsx").then((module) => ({ default: module.WorkspaceSignals }));
const loadWorkspaceMembers = () =>
  import("./workspace-members.tsx").then((module) => ({ default: module.WorkspaceMembers }));
const loadWorkspaceOverview = () =>
  import("./workspace-overview.tsx").then((module) => ({ default: module.WorkspaceOverview }));
const loadWorkspaceRepositories = () =>
  import("./workspace-repositories.tsx").then((module) => ({
    default: module.WorkspaceRepositories,
  }));
const loadWorkspaceSettings = () =>
  import("./workspace-settings.tsx").then((module) => ({ default: module.WorkspaceSettings }));
const loadIncidentBoard = () =>
  import("./incident-board.tsx").then((module) => ({ default: module.IncidentBoard }));

const AccountSettings = lazy(loadAccountSettings);
const WorkspaceSignals = lazy(loadWorkspaceSignals);
const WorkspaceMembers = lazy(loadWorkspaceMembers);
const WorkspaceOverview = lazy(loadWorkspaceOverview);
const WorkspaceRepositories = lazy(loadWorkspaceRepositories);
const WorkspaceSettings = lazy(loadWorkspaceSettings);
const IncidentBoard = lazy(loadIncidentBoard);

const loadMobileNavigationSheet = () =>
  import("./mobile-navigation-sheet.tsx").then((module) => ({
    default: module.MobileNavigationSheet,
  }));
const MobileNavigationSheet = lazy(loadMobileNavigationSheet);
const loadCreateWorkspaceDialog = () =>
  import("./create-workspace-dialog.tsx").then((module) => ({
    default: module.CreateWorkspaceDialogFrame,
  }));
const CreateWorkspaceDialogFrame = lazy(loadCreateWorkspaceDialog);

const sectionLoaders: Record<Section, () => Promise<unknown>> = {
  overview: loadWorkspaceOverview,
  incidents: loadIncidentBoard,
  signals: loadWorkspaceSignals,
  repositories: loadWorkspaceRepositories,
  integrations: loadWorkspaceSignals,
  members: loadWorkspaceMembers,
  settings: loadWorkspaceSettings,
  account: loadAccountSettings,
};

const icons = {
  overview: LayoutDashboard,
  incidents: CircleAlert,
  signals: Radio,
  repositories: FolderGit2,
  integrations: Workflow,
  members: Users,
  settings: Settings2,
  account: ShieldCheck,
};
const subscribeHash = (notify: () => void) => {
  window.addEventListener("hashchange", notify);
  return () => window.removeEventListener("hashchange", notify);
};
const readHash = () => sectionFromHash(window.location.hash);
const useSection = () => useSyncExternalStore(subscribeHash, readHash, () => "overview" as const);

function Navigation({
  section,
  hasWorkspace,
  onNavigate,
}: {
  section: Section;
  hasWorkspace: boolean;
  onNavigate?: () => void;
}) {
  return (
    <nav aria-label="Workspace sections" className="grid gap-6">
      {(["Monitor", "Workspace", "Manage"] as const).map((group) => {
        const items = (Object.keys(sections) as Section[]).filter(
          (id) =>
            sections[id].group === group && (hasWorkspace || id === "overview" || id === "account"),
        );
        return items.length ? (
          <div key={group}>
            <p className="eyebrow mb-2 px-3">{group}</p>
            <div className="grid gap-1">
              {items.map((id) => {
                const Icon = icons[id];
                return (
                  <a
                    key={id}
                    href={`#${id}`}
                    aria-current={section === id ? "page" : undefined}
                    onClick={onNavigate}
                    onFocus={() => void sectionLoaders[id]()}
                    onPointerEnter={() => void sectionLoaders[id]()}
                    className="sidebar-link"
                  >
                    <Icon className="size-4 opacity-75" aria-hidden="true" />
                    {sections[id].label}
                  </a>
                );
              })}
            </div>
          </div>
        ) : null;
      })}
    </nav>
  );
}

export function WorkspaceShell({ user }: { user: Session["user"] }) {
  const section = useSection();
  const workspaces = useAtomValue(workspaceListViewAtom);
  const refreshWorkspaces = useAtomRefresh(workspacesAtom);
  const active = resultValue(useAtomValue(activeWorkspaceAtom)) ?? null;
  const logout = useAtomSet(logoutAtom);
  const logoutResult = useAtomValue(logoutAtom);
  const logoutProblem = resultProblem(logoutResult);
  const [mobileOpen, setMobileOpen] = useState(false);
  const [mobileReady, setMobileReady] = useState(false);
  const mobileButton = useRef<HTMLButtonElement>(null);
  const openMobileNavigation = () => {
    void loadMobileNavigationSheet();
    setMobileReady(true);
    setMobileOpen(true);
  };
  const list = workspaces._tag === "Success" ? workspaces.value : null;
  const hasWorkspace = !!list?.workspaces.length && active !== null;
  const activeWorkspace = list?.workspaces.find((workspace) => workspace.id === active);

  let body: ReactNode;
  if (workspaces._tag === "Initial") {
    body = <LoadingState label="Loading workspaces…" />;
  } else if (workspaces._tag === "Failure") {
    body = (
      <div className="space-y-4">
        <ProblemNote
          problem={
            resultProblem(workspaces) ?? {
              message: "Workspaces could not be loaded.",
              reauthorize: false,
            }
          }
        />
        <Button variant="outline" disabled={workspaces.waiting} onClick={refreshWorkspaces}>
          {workspaces.waiting ? "Retrying…" : "Retry workspaces"}
        </Button>
      </div>
    );
  } else if (!hasWorkspace || active === null) {
    body = section === "account" ? <AccountSettings /> : <NoWorkspaces />;
  } else {
    body = (
      <div key={active} className="workspace-page page-arrive">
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
    );
  }

  return (
    <div className="min-h-screen lg:grid lg:grid-cols-[240px_minmax(0,1fr)]">
      <a
        href="#workspace-main"
        className="skip-link"
        onClick={(event) => {
          event.preventDefault();
          document.getElementById("workspace-main")?.focus();
        }}
      >
        Skip to content
      </a>
      <aside
        aria-label="Workspace sidebar"
        className="sticky top-0 hidden h-screen flex-col border-r border-sidebar-border bg-sidebar text-sidebar-foreground lg:flex"
      >
        <div className="flex h-18 items-center px-6">
          <Brand />
        </div>
        <div className="px-4 pb-7">
          {list?.workspaces.length ? (
            <WorkspaceSwitcher list={list} activeID={active} />
          ) : (
            <CreateWorkspaceDialog />
          )}
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto px-3">
          <Navigation section={section} hasWorkspace={hasWorkspace} />
        </div>
        <div className="m-4 rounded-lg border border-sidebar-border p-3.5">
          <div className="flex items-center gap-2 text-xs font-medium">
            <Activity className="size-3.5 text-primary" aria-hidden="true" />
            Your infrastructure.
          </div>
          <p className="mt-1.5 text-[11px] leading-relaxed text-muted-foreground">
            Your data. Your intelligence.
            <br />
            Self-hosted, by design.
          </p>
        </div>
        <div className="flex items-center gap-2 border-t border-sidebar-border px-5 py-4 text-[10px] font-medium tracking-widest text-muted-foreground">
          <span className="size-1.5 rounded-full bg-primary" />
          SIGNALOPS <span className="ml-auto font-mono">/ 01</span>
        </div>
      </aside>
      <div className="min-w-0">
        <header className="sticky top-0 z-20 flex h-16 items-center justify-between gap-3 border-b bg-background/95 px-4 backdrop-blur-sm sm:px-8 lg:px-10">
          <div className="flex min-w-0 items-center gap-3">
            <Button
              variant="outline"
              size="icon"
              className="lg:hidden"
              aria-label="Open navigation"
              ref={mobileButton}
              aria-expanded={mobileOpen}
              onClick={openMobileNavigation}
              onFocus={() => void loadMobileNavigationSheet()}
              onPointerEnter={() => void loadMobileNavigationSheet()}
            >
              <Menu className="size-4" aria-hidden="true" />
            </Button>
            {mobileReady ? (
              <Suspense fallback={null}>
                <MobileNavigationSheet
                  open={mobileOpen}
                  onOpenChange={setMobileOpen}
                  onCloseAutoFocus={() => mobileButton.current?.focus()}
                >
                  <div className="mb-6">
                    {list?.workspaces.length ? (
                      <WorkspaceSwitcher list={list} activeID={active} />
                    ) : (
                      <CreateWorkspaceDialog />
                    )}
                  </div>
                  <Navigation
                    section={section}
                    hasWorkspace={hasWorkspace}
                    onNavigate={() => setMobileOpen(false)}
                  />
                </MobileNavigationSheet>
              </Suspense>
            ) : null}
            <span className="hidden max-w-48 truncate text-xs text-muted-foreground sm:inline">
              {activeWorkspace?.name ?? "Your workspace"}
            </span>
            <span className="hidden text-border sm:inline" aria-hidden="true">
              /
            </span>
            <span className="truncate text-xs font-medium">{sections[section].label}</span>
          </div>
          <div className="flex shrink-0 items-center gap-2">
            <span className="eyebrow mr-2 hidden md:block">Self-hosted</span>
            <ThemeMenu />
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button
                  variant="outline"
                  className="gap-2"
                  aria-label={`Account menu for ${user.login}`}
                >
                  <span className="grid size-5 place-items-center rounded bg-accent text-[10px] font-semibold text-accent-foreground">
                    {user.login.slice(0, 2).toUpperCase()}
                  </span>
                  <span className="hidden max-w-32 truncate sm:inline">{user.login}</span>
                  <ChevronsUpDown className="size-3 text-muted-foreground" aria-hidden="true" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="w-56">
                <DropdownMenuLabel className="truncate">@{user.login}</DropdownMenuLabel>
                <DropdownMenuSeparator />
                <DropdownMenuItem asChild>
                  <a href="#account">
                    <ShieldCheck className="size-4" aria-hidden="true" />
                    Account & sessions
                  </a>
                </DropdownMenuItem>
                <DropdownMenuSeparator />
                <DropdownMenuItem disabled={logoutResult.waiting} onSelect={() => logout()}>
                  <LogOut className="size-4" aria-hidden="true" />
                  {logoutResult.waiting ? "Signing out…" : "Sign out"}
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
        </header>
        <main
          id="workspace-main"
          tabIndex={-1}
          className="mx-auto max-w-[1440px] px-4 py-7 outline-none sm:px-8 sm:py-10 lg:px-10"
        >
          {logoutProblem && !logoutResult.waiting ? (
            <ProblemNote problem={logoutProblem} className="mb-5" />
          ) : null}
          <Suspense fallback={<LoadingState label="Loading section…" />}>{body}</Suspense>
        </main>
      </div>
    </div>
  );
}

function WorkspaceSwitcher({ list, activeID }: { list: WorkspaceList; activeID: string | null }) {
  const [createOpen, setCreateOpen] = useState(false);
  const [createReady, setCreateReady] = useState(false);
  const switcherButton = useRef<HTMLButtonElement>(null);
  const openCreateWorkspace = () => {
    void loadCreateWorkspaceDialog();
    setCreateReady(true);
    setCreateOpen(true);
  };
  const switchWorkspace = useAtomSet(switchWorkspaceAtom);
  const switchResult = useAtomValue(switchWorkspaceAtom);
  const activeWorkspace = list.workspaces.find((workspace) => workspace.id === activeID);
  const problem = resultProblem(switchResult);
  return (
    <div>
      <DropdownMenu onOpenChange={(open) => open && void loadCreateWorkspaceDialog()}>
        <DropdownMenuTrigger asChild>
          <Button
            ref={switcherButton}
            variant="outline"
            className="h-auto w-full justify-start gap-2.5 bg-card px-3 py-3 text-left"
            disabled={switchResult.waiting}
          >
            <span className="grid size-7 shrink-0 place-items-center rounded-md border bg-muted text-xs font-semibold">
              {(activeWorkspace?.name ?? "W").slice(0, 1).toUpperCase()}
            </span>
            <span className="min-w-0 flex-1">
              <span className="block truncate text-xs font-medium">
                {activeWorkspace?.name ?? "Choose workspace"}
              </span>
              <span className="mt-0.5 block text-[10px] font-normal capitalize text-muted-foreground">
                {switchResult.waiting ? "Switching…" : (activeWorkspace?.role ?? "Workspace")}
              </span>
            </span>
            <ChevronsUpDown
              className="size-3.5 shrink-0 text-muted-foreground"
              aria-hidden="true"
            />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="start" className="w-64">
          <DropdownMenuLabel>Workspaces</DropdownMenuLabel>
          <DropdownMenuSeparator />
          {list.workspaces.map((workspace) => (
            <DropdownMenuItem
              key={workspace.id}
              disabled={switchResult.waiting}
              onSelect={() => {
                if (workspace.id !== activeID) switchWorkspace({ workspaceID: workspace.id });
              }}
            >
              <span className="min-w-0 flex-1 truncate">{workspace.name}</span>
              <span className="text-[10px] text-muted-foreground">{workspace.role}</span>
              {workspace.id === activeID ? <Check className="size-3.5" aria-hidden="true" /> : null}
            </DropdownMenuItem>
          ))}
          <DropdownMenuSeparator />
          <DropdownMenuItem onSelect={openCreateWorkspace}>
            <Plus className="size-4" aria-hidden="true" />
            Create workspace
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      {switchResult.waiting ? (
        <span role="status" className="sr-only">
          Switching workspace…
        </span>
      ) : null}
      {problem && !switchResult.waiting ? <ProblemNote problem={problem} className="mt-2" /> : null}
      {createReady ? (
        <Suspense fallback={null}>
          <CreateWorkspaceDialogFrame
            open={createOpen}
            onOpenChange={setCreateOpen}
            onCloseAutoFocus={() => switcherButton.current?.focus()}
            description="A shared home for your repositories, signals, and team."
          >
            <CreateWorkspaceForm onCreated={() => setCreateOpen(false)} />
          </CreateWorkspaceDialogFrame>
        </Suspense>
      ) : null}
    </div>
  );
}

function CreateWorkspaceDialog() {
  const [open, setOpen] = useState(false);
  const [ready, setReady] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const openDialog = () => {
    void loadCreateWorkspaceDialog();
    setReady(true);
    setOpen(true);
  };
  return (
    <>
      <Button
        ref={button}
        variant="outline"
        className="w-full"
        aria-haspopup="dialog"
        aria-expanded={open}
        onClick={openDialog}
        onFocus={() => void loadCreateWorkspaceDialog()}
        onPointerEnter={() => void loadCreateWorkspaceDialog()}
      >
        <Plus className="size-4" aria-hidden="true" />
        Create workspace
      </Button>
      {ready ? (
        <Suspense fallback={null}>
          <CreateWorkspaceDialogFrame
            open={open}
            onOpenChange={setOpen}
            onCloseAutoFocus={() => button.current?.focus()}
            description="Connect your team and your software."
          >
            <CreateWorkspaceForm onCreated={() => setOpen(false)} />
          </CreateWorkspaceDialogFrame>
        </Suspense>
      ) : null}
    </>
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
      className="grid w-full max-w-xl gap-4"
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
      <label className={fieldLabel}>
        Workspace name
        <Input
          value={name}
          onChange={(event) => setName(event.target.value)}
          maxLength={80}
          placeholder="e.g. Platform engineering"
          required
        />
      </label>
      <label className={fieldLabel}>
        <span>
          Description <span className="font-normal text-muted-foreground">(optional)</span>
        </span>
        <Textarea
          value={description}
          onChange={(event) => setDescription(event.target.value)}
          maxLength={500}
          placeholder="What does this workspace look after?"
          rows={compact ? 2 : 3}
        />
      </label>
      <Button
        type="submit"
        className="justify-self-start"
        disabled={result.waiting || name.trim() === ""}
      >
        <Plus className="size-3.5" aria-hidden="true" />
        {result.waiting ? "Creating…" : "Create workspace"}
      </Button>
      {problem && !result.waiting ? <ProblemNote problem={problem} /> : null}
    </form>
  );
}

function NoWorkspaces() {
  return (
    <div className="mx-auto max-w-xl py-10">
      <Badge tone="good">A fresh start</Badge>
      <h1 className="mt-5 text-3xl font-semibold tracking-tight">A home for your signal.</h1>
      <p className="mt-3 mb-8 text-sm leading-relaxed text-muted-foreground">
        Create your first workspace to bring repositories, monitoring signals, and your team
        together. You can always add more later.
      </p>
      <div className="rounded-xl border bg-card p-6">
        <CreateWorkspaceForm />
      </div>
      <a
        href="#account"
        className="mt-6 inline-flex items-center gap-1.5 text-xs text-muted-foreground hover:text-foreground"
      >
        Manage your sessions
        <ArrowUpRight className="size-3" aria-hidden="true" />
      </a>
    </div>
  );
}
