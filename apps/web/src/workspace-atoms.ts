import { Effect, Semaphore } from "effect";
import { AsyncResult, Atom, AtomRegistry } from "effect/reactivity";
import { ApiError, fetchInstallations, fetchRepositories, mutate } from "./auth-api.ts";
import { registerSessionReset, sessionAtom, whenSignedIn, withSession } from "./auth-atoms.ts";
import {
  Member,
  WorkspaceDetail,
  WorkspaceRepository,
  WorkspaceSchema,
  fetchAuditPage,
  fetchMembersPage,
  fetchWorkspaceDetail,
  fetchWorkspaceRepositories,
  fetchWorkspaces,
  mutateJson,
  mutateWorkspace,
  mutateWorkspaceJson,
} from "./workspace-api.ts";
import type { AuditEvent, MembersPage, WorkspaceList } from "./workspace-api.ts";

const emptyWorkspaceList: WorkspaceList = { workspaces: [], active_workspace_id: null };
const unauthorized = () => new ApiError({ status: 401, code: "unauthorized" });

const workspaceListUserIDs = new Set<string>();
export const workspacesFor = Atom.family((userID: string) => {
  workspaceListUserIDs.add(userID);
  return Atom.make((get) =>
    get
      .result(sessionAtom, { suspendOnWaiting: true })
      .pipe(
        Effect.flatMap((session) =>
          session === null || session.user.id !== userID
            ? Effect.succeed(emptyWorkspaceList)
            : fetchWorkspaces,
        ),
      ),
  ).pipe(Atom.refreshOnWindowFocus);
});

const workspacesBaseAtom = Atom.make((get) =>
  get
    .result(sessionAtom, { suspendOnWaiting: true })
    .pipe(
      Effect.flatMap((session) =>
        session === null
          ? Effect.succeed(null)
          : get.result(workspacesFor(session.user.id), { suspendOnWaiting: true }),
      ),
    ),
);

export const workspacesAtom = Atom.readable(
  (get) => get(workspacesBaseAtom),
  (refresh) => {
    for (const userID of workspaceListUserIDs) refresh(workspacesFor(userID));
  },
);

export const selectedWorkspaceAtom = Atom.make<string | null>(null);

export const activeWorkspaceAtom = Atom.make((get) => {
  const selected = get(selectedWorkspaceAtom);
  return AsyncResult.map(get(workspacesAtom), (list) => {
    if (list === null || list.workspaces.length === 0) return null;
    if (selected !== null && list.workspaces.some((workspace) => workspace.id === selected)) {
      return selected;
    }
    if (
      list.active_workspace_id !== null &&
      list.workspaces.some((workspace) => workspace.id === list.active_workspace_id)
    ) {
      return list.active_workspace_id;
    }
    return list.workspaces[0]?.id ?? null;
  });
});

const refreshWorkspaceList = (registry: AtomRegistry.AtomRegistry) => {
  const session = registry.get(sessionAtom);
  if (session._tag === "Success" && session.value !== null) {
    registry.refresh(workspacesFor(session.value.user.id));
  } else {
    registry.refresh(workspacesAtom);
  }
};

const refreshAccessChanged = (
  registry: AtomRegistry.AtomRegistry,
  workspaceID: string,
  error: ApiError,
) => {
  if (error.code !== "workspace_not_found" && error.code !== "insufficient_role") return;
  refreshWorkspaceList(registry);
  registry.refresh(workspaceDetailFor(workspaceID));
};

const switchWorkspaceSemaphore = Semaphore.makeUnsafe(1);

export const switchWorkspaceAtom = Atom.fn<{ workspaceID: string }>()(
  ({ workspaceID }, { registry }) => {
    const restore = (error: ApiError) =>
      Effect.sync(() => {
        if (registry.get(selectedWorkspaceAtom) === workspaceID) {
          registry.set(selectedWorkspaceAtom, null);
        }
        refreshWorkspaceList(registry);
        refreshAccessChanged(registry, workspaceID, error);
      });
    const persist = Effect.suspend(() =>
      registry.get(selectedWorkspaceAtom) === workspaceID
        ? withSession(registry, (csrf) =>
            mutate("/api/auth/active-workspace", "PUT", csrf, { workspace_id: workspaceID }),
          ).pipe(Effect.tap(() => Effect.sync(() => refreshWorkspaceList(registry))))
        : Effect.void,
    );
    return Effect.sync(() => registry.set(selectedWorkspaceAtom, workspaceID)).pipe(
      Effect.andThen(switchWorkspaceSemaphore.withPermit(persist)),
      Effect.tapError(restore),
    );
  },
  { concurrent: true },
);

const gated = <A>(
  get: Atom.AtomContext,
  load: Effect.Effect<A, ApiError>,
): Effect.Effect<A, ApiError> =>
  get
    .result(sessionAtom, { suspendOnWaiting: true })
    .pipe(
      Effect.flatMap((session): Effect.Effect<A, ApiError> =>
        session === null ? Effect.fail(unauthorized()) : load,
      ),
    );

export const workspaceDetailFor = Atom.family((workspaceID: string) =>
  Atom.make((get) => gated(get, fetchWorkspaceDetail(workspaceID))).pipe(Atom.refreshOnWindowFocus),
);

const fetchAllMembers = Effect.fn("workspace.fetchAllMembers")(function* (workspaceID: string) {
  const members: Array<Member> = [];
  let cursor: string | null = null;
  do {
    const page: MembersPage = yield* fetchMembersPage(workspaceID, cursor);
    members.push(...page.members);
    cursor = page.next_cursor;
  } while (cursor !== null);
  return members;
});

export const workspaceMembersFor = Atom.family((workspaceID: string) =>
  Atom.make((get) => gated(get, fetchAllMembers(workspaceID))),
);

export const workspaceRepositoriesFor = Atom.family((workspaceID: string) =>
  Atom.make((get) =>
    gated(get, fetchWorkspaceRepositories(workspaceID)).pipe(
      Effect.map((response) => response.repositories),
    ),
  ),
);

const auditFirstFor = Atom.family((workspaceID: string) =>
  Atom.make((get) => gated(get, fetchAuditPage(workspaceID))),
);

type AuditExtra = {
  readonly events: ReadonlyArray<AuditEvent>;
  readonly nextCursor: string | null;
  readonly started: boolean;
  readonly loading: boolean;
  readonly error?: ApiError;
};
const emptyAuditExtra: AuditExtra = {
  events: [],
  nextCursor: null,
  started: false,
  loading: false,
};
const auditExtraFor = Atom.family((_workspaceID: string) => Atom.make<AuditExtra>(emptyAuditExtra));

export type AuditCollection = {
  readonly events: ReadonlyArray<AuditEvent>;
  readonly nextCursor: string | null;
  readonly loadingMore: boolean;
  readonly loadMoreError?: ApiError;
};

export const workspaceAuditFor = Atom.family((workspaceID: string) =>
  Atom.make((get) => {
    const extra = get(auditExtraFor(workspaceID));
    return AsyncResult.map(get(auditFirstFor(workspaceID)), (page): AuditCollection => ({
      events: [...page.events, ...extra.events],
      nextCursor: extra.started ? extra.nextCursor : page.next_cursor,
      loadingMore: extra.loading,
      ...(extra.error === undefined ? {} : { loadMoreError: extra.error }),
    }));
  }),
);

const refreshAudit = (registry: AtomRegistry.AtomRegistry, workspaceID: string) => {
  registry.set(auditExtraFor(workspaceID), emptyAuditExtra);
  registry.refresh(auditFirstFor(workspaceID));
};

export const refreshWorkspaceAuditAtom = Atom.fn<{ workspaceID: string }>()(
  ({ workspaceID }, { registry }) => Effect.sync(() => refreshAudit(registry, workspaceID)),
);

const refreshWorkspaceResources = (
  registry: AtomRegistry.AtomRegistry,
  workspaceID: string,
  resources: {
    readonly detail?: boolean;
    readonly members?: boolean;
    readonly repositories?: boolean;
    readonly audit?: boolean;
    readonly list?: boolean;
  },
) => {
  if (resources.detail) registry.refresh(workspaceDetailFor(workspaceID));
  if (resources.members) registry.refresh(workspaceMembersFor(workspaceID));
  if (resources.repositories) registry.refresh(workspaceRepositoriesFor(workspaceID));
  if (resources.audit) refreshAudit(registry, workspaceID);
  if (resources.list) refreshWorkspaceList(registry);
};

export const loadMoreAuditAtom = Atom.fn<{ workspaceID: string }>()(
  ({ workspaceID }, { registry }) => {
    const atom = auditExtraFor(workspaceID);
    const current = registry.get(atom);
    if (current.loading) return Effect.void;
    const first = registry.get(auditFirstFor(workspaceID));
    if (first._tag !== "Success") return Effect.void;
    const cursor = current.started ? current.nextCursor : first.value.next_cursor;
    if (cursor === null) return Effect.void;
    const write = (value: AuditExtra) => Effect.sync(() => registry.set(atom, value));
    const loading = { ...current, loading: true, error: undefined };
    const writeIfCurrent = (value: AuditExtra) =>
      Effect.sync(() => {
        if (registry.get(atom) === loading) registry.set(atom, value);
      });
    return write(loading).pipe(
      Effect.andThen(fetchAuditPage(workspaceID, cursor)),
      Effect.andThen((page) =>
        writeIfCurrent({
          events: [...current.events, ...page.events],
          nextCursor: page.next_cursor,
          started: true,
          loading: false,
        }),
      ),
      Effect.tapError((error) =>
        writeIfCurrent({ ...current, started: true, nextCursor: cursor, loading: false, error }),
      ),
    );
  },
  { concurrent: true },
);

export type RepositoryRow = {
  readonly connected: boolean;
  readonly status: "pending" | "saved" | "failed";
  readonly code?: string;
};
const rowWorkspaceKeys = new Set<string>();
export const repositoryRowsFor = Atom.family((workspaceID: string) => {
  rowWorkspaceKeys.add(workspaceID);
  return Atom.make<ReadonlyMap<number, RepositoryRow>>(new Map());
});

type DetailOverlay = {
  readonly values: { readonly name?: string; readonly description?: string };
  readonly status: "pending";
};
const overlayWorkspaceKeys = new Set<string>();
export const detailOverlayFor = Atom.family((workspaceID: string) => {
  overlayWorkspaceKeys.add(workspaceID);
  return Atom.make<DetailOverlay | null>(null);
});

export const workspaceDetailViewFor = Atom.family((workspaceID: string) =>
  Atom.make((get) =>
    AsyncResult.map(get(workspaceDetailFor(workspaceID)), (detail) => {
      const overlay = get(detailOverlayFor(workspaceID));
      if (overlay === null) return detail;
      return {
        ...detail,
        ...(overlay.values.name === undefined ? {} : { name: overlay.values.name }),
        ...(overlay.values.description === undefined
          ? {}
          : { description: overlay.values.description }),
      };
    }),
  ),
);

export const workspaceListViewAtom = Atom.make((get) =>
  AsyncResult.map(get(workspacesAtom), (list) => {
    if (list === null) return null;
    return {
      ...list,
      workspaces: list.workspaces.map((workspace) => {
        const overlay = get(detailOverlayFor(workspace.id));
        return overlay?.values.name === undefined
          ? workspace
          : { ...workspace, name: overlay.values.name };
      }),
    };
  }),
);

export type MemberRow = { readonly status: "pending" | "failed"; readonly code?: string };
const memberWorkspaceKeys = new Set<string>();
export const memberRowsFor = Atom.family((workspaceID: string) => {
  memberWorkspaceKeys.add(workspaceID);
  return Atom.make<ReadonlyMap<string, MemberRow>>(new Map());
});

export const createWorkspaceAtom = Atom.fn<{ name: string; description: string }>()(
  ({ name, description }, { registry }) =>
    withSession(registry, (csrf) =>
      mutateJson(WorkspaceSchema, "/api/workspaces", "POST", csrf, { name, description }),
    ).pipe(
      Effect.tap((workspace) =>
        Effect.sync(() => {
          refreshWorkspaceList(registry);
          registry.set(selectedWorkspaceAtom, workspace.id);
        }),
      ),
    ),
);

const settleAtom = <A, E>(
  registry: AtomRegistry.AtomRegistry,
  atom: Atom.Atom<AsyncResult.AsyncResult<A, E>>,
) =>
  AtomRegistry.getResult(registry, atom, { suspendOnWaiting: true }).pipe(
    Effect.asVoid,
    Effect.catch(() => Effect.void),
  );

const refreshAndSettleAtom = <A, E>(
  registry: AtomRegistry.AtomRegistry,
  atom: Atom.Atom<AsyncResult.AsyncResult<A, E>>,
) => Effect.sync(() => registry.refresh(atom)).pipe(Effect.andThen(settleAtom(registry, atom)));

const settleWorkspaceList = (registry: AtomRegistry.AtomRegistry) => {
  const session = registry.get(sessionAtom);
  if (session._tag !== "Success" || session.value === null) return Effect.void;
  const entry = workspacesFor(session.value.user.id);
  return Effect.sync(() => refreshWorkspaceList(registry)).pipe(
    Effect.andThen(settleAtom(registry, entry)),
    Effect.andThen(settleAtom(registry, workspacesAtom)),
  );
};

export const updateWorkspaceAtom = Atom.family((workspaceID: string) =>
  Atom.fn<{
    name?: string;
    description?: string;
  }>()(({ name, description }, { registry }) => {
    const overlay = detailOverlayFor(workspaceID);
    const values = {
      ...(name === undefined ? {} : { name }),
      ...(description === undefined ? {} : { description }),
    };
    const settleUpdatedValues = refreshAndSettleAtom(
      registry,
      workspaceDetailFor(workspaceID),
    ).pipe(
      Effect.andThen(name === undefined ? Effect.void : settleWorkspaceList(registry)),
      Effect.andThen(
        Effect.sync(() => {
          registry.set(overlay, null);
          refreshWorkspaceResources(registry, workspaceID, { audit: true });
        }),
      ),
    );
    return Effect.sync(() => registry.set(overlay, { values, status: "pending" })).pipe(
      Effect.andThen(
        withSession(registry, (csrf) =>
          mutateWorkspaceJson(WorkspaceDetail, workspaceID, "PATCH", csrf, "", values),
        ),
      ),
      Effect.andThen(settleUpdatedValues),
      Effect.tapError((error) =>
        Effect.sync(() => {
          registry.set(overlay, null);
          refreshAccessChanged(registry, workspaceID, error);
        }),
      ),
    );
  }),
);

export const deleteWorkspaceAtom = Atom.family((workspaceID: string) =>
  Atom.fn<{ confirmSlug: string }>()(({ confirmSlug }, { registry }) =>
    withSession(registry, (csrf) =>
      mutateWorkspace(workspaceID, "DELETE", csrf, "", { confirm_slug: confirmSlug }),
    ).pipe(
      Effect.tap(() =>
        Effect.sync(() => {
          if (registry.get(selectedWorkspaceAtom) === workspaceID) {
            registry.set(selectedWorkspaceAtom, null);
          }
          refreshWorkspaceList(registry);
        }),
      ),
      Effect.tapError((error) =>
        Effect.sync(() => refreshAccessChanged(registry, workspaceID, error)),
      ),
    ),
  ),
);

const setMemberRow = (
  registry: AtomRegistry.AtomRegistry,
  workspaceID: string,
  userID: string,
  row: MemberRow | null,
) => {
  const atom = memberRowsFor(workspaceID);
  const next = new Map(registry.get(atom));
  if (row === null) next.delete(userID);
  else next.set(userID, row);
  registry.set(atom, next);
};

const refreshMembership = (registry: AtomRegistry.AtomRegistry, workspaceID: string) =>
  refreshWorkspaceResources(registry, workspaceID, {
    detail: true,
    members: true,
    audit: true,
    list: true,
  });

export const addMemberAtom = Atom.family((workspaceID: string) =>
  Atom.fn<{
    username: string;
    role: "member" | "admin";
  }>()(({ username, role }, { registry }) =>
    withSession(registry, (csrf) =>
      mutateWorkspaceJson(Member, workspaceID, "POST", csrf, "/members", { username, role }),
    ).pipe(
      Effect.tap(() => Effect.sync(() => refreshMembership(registry, workspaceID))),
      Effect.tapError((error) =>
        Effect.sync(() => refreshAccessChanged(registry, workspaceID, error)),
      ),
    ),
  ),
);

export const changeMemberRoleAtom = Atom.fn<{
  workspaceID: string;
  userID: string;
  role: "member" | "admin";
}>()(
  ({ workspaceID, userID, role }, { registry }) =>
    Effect.sync(() => setMemberRow(registry, workspaceID, userID, { status: "pending" })).pipe(
      Effect.andThen(
        withSession(registry, (csrf) =>
          mutateWorkspaceJson(
            Member,
            workspaceID,
            "PATCH",
            csrf,
            `/members/${encodeURIComponent(userID)}`,
            { role },
          ),
        ),
      ),
      Effect.tap(() =>
        Effect.sync(() => {
          setMemberRow(registry, workspaceID, userID, null);
          refreshMembership(registry, workspaceID);
        }),
      ),
      Effect.tapError((error) =>
        Effect.sync(() => {
          setMemberRow(registry, workspaceID, userID, { status: "failed", code: error.code });
          refreshAccessChanged(registry, workspaceID, error);
        }),
      ),
    ),
  { concurrent: true },
);

export const removeMemberAtom = Atom.fn<{
  workspaceID: string;
  userID: string;
  self: boolean;
}>()(
  ({ workspaceID, userID, self }, { registry }) =>
    Effect.sync(() => setMemberRow(registry, workspaceID, userID, { status: "pending" })).pipe(
      Effect.andThen(
        withSession(registry, (csrf) =>
          mutateWorkspace(workspaceID, "DELETE", csrf, `/members/${encodeURIComponent(userID)}`),
        ),
      ),
      Effect.tap(() =>
        Effect.sync(() => {
          setMemberRow(registry, workspaceID, userID, null);
          if (self && registry.get(selectedWorkspaceAtom) === workspaceID) {
            registry.set(selectedWorkspaceAtom, null);
          }
          refreshMembership(registry, workspaceID);
        }),
      ),
      Effect.tapError((error) =>
        Effect.sync(() => {
          setMemberRow(registry, workspaceID, userID, { status: "failed", code: error.code });
          refreshAccessChanged(registry, workspaceID, error);
        }),
      ),
    ),
  { concurrent: true },
);

export const transferOwnershipAtom = Atom.family((workspaceID: string) =>
  Atom.fn<{ userID: string }>()(({ userID }, { registry }) =>
    withSession(registry, (csrf) =>
      mutateWorkspace(workspaceID, "POST", csrf, "/transfer-ownership", { user_id: userID }),
    ).pipe(
      Effect.tap(() =>
        Effect.sync(() => {
          refreshWorkspaceResources(registry, workspaceID, {
            detail: true,
            members: true,
            audit: true,
            list: true,
          });
        }),
      ),
      Effect.tapError((error) =>
        Effect.sync(() => refreshAccessChanged(registry, workspaceID, error)),
      ),
    ),
  ),
);

type RepositoryMutation = {
  workspaceID: string;
  repositoryID: number;
  installationID: number;
  connected: boolean;
  /**
   * Look the repository up in the user's current installations instead of trusting
   * `installationID`, which is stale once the GitHub App has been reinstalled.
   */
  reconnect?: boolean;
};

const currentInstallationFor = (repositoryID: number) =>
  fetchInstallations.pipe(
    Effect.flatMap((installations) =>
      Effect.findFirst(installations, (installation) =>
        fetchRepositories(installation.id).pipe(
          Effect.map((repositories) =>
            repositories.some((repository) => repository.id === repositoryID),
          ),
        ),
      ),
    ),
    Effect.flatMap((installation) =>
      installation._tag === "Some"
        ? Effect.succeed(installation.value.id)
        : Effect.fail(new ApiError({ status: 404, code: "repository_not_accessible" })),
    ),
  );

const repositoryMutationEffect = (registry: AtomRegistry.AtomRegistry, input: RepositoryMutation) =>
  withSession(registry, (csrf) =>
    input.connected
      ? (input.reconnect
          ? currentInstallationFor(input.repositoryID)
          : Effect.succeed(input.installationID)
        ).pipe(
          Effect.flatMap((installationID) =>
            mutateWorkspaceJson(
              WorkspaceRepository,
              input.workspaceID,
              "POST",
              csrf,
              "/repositories",
              { repository_id: input.repositoryID, installation_id: installationID },
            ),
          ),
        )
      : mutateWorkspace(input.workspaceID, "DELETE", csrf, `/repositories/${input.repositoryID}`),
  );

/** Concurrent so repository rows never cancel or block one another. */
export const mutateRepositoryAtom = Atom.fn<RepositoryMutation>()(
  (input, { registry }) => {
    const atom = repositoryRowsFor(input.workspaceID);
    const setRow = (row: RepositoryRow) =>
      Effect.sync(() =>
        registry.set(atom, new Map(registry.get(atom)).set(input.repositoryID, row)),
      );
    return setRow({ connected: input.connected, status: "pending" }).pipe(
      Effect.andThen(repositoryMutationEffect(registry, input)),
      Effect.andThen(
        Effect.sync(() => registry.refresh(workspaceRepositoriesFor(input.workspaceID))),
      ),
      Effect.andThen(
        AtomRegistry.getResult(registry, workspaceRepositoriesFor(input.workspaceID), {
          suspendOnWaiting: true,
        }),
      ),
      Effect.andThen(setRow({ connected: input.connected, status: "saved" })),
      Effect.tap(() =>
        Effect.sync(() =>
          refreshWorkspaceResources(registry, input.workspaceID, { detail: true, audit: true }),
        ),
      ),
      Effect.tapError((error) =>
        Effect.sync(() => {
          registry.set(
            atom,
            new Map(registry.get(atom)).set(input.repositoryID, {
              connected: input.connected,
              status: "failed",
              code: error.code,
            }),
          );
          refreshAccessChanged(registry, input.workspaceID, error);
        }),
      ),
    );
  },
  { concurrent: true },
);

/** Refetches when the tab becomes visible again, e.g. after installing the GitHub App. */
export const installationsAtom = Atom.make((get) => whenSignedIn(get, fetchInstallations, [])).pipe(
  Atom.refreshOnWindowFocus,
);
export const selectedInstallationAtom = Atom.make<number | null>(null);
/** The chosen installation, falling back to the first one available. */
export const activeInstallationAtom = Atom.make((get) => {
  const selected = get(selectedInstallationAtom);
  return AsyncResult.map(
    get(installationsAtom),
    (installations) =>
      installations.find((item) => item.id === selected)?.id ?? installations[0]?.id,
  );
});
export const gitHubRepositoriesFor = Atom.family((installationID: number) =>
  Atom.make((get) => whenSignedIn(get, fetchRepositories(installationID), [])),
);

const resetWorkspaceSessionState = (registry: AtomRegistry.AtomRegistry) => {
  registry.set(selectedWorkspaceAtom, null);
  registry.set(selectedInstallationAtom, null);
  for (const workspaceID of rowWorkspaceKeys) {
    registry.set(repositoryRowsFor(workspaceID), new Map());
  }
  for (const workspaceID of overlayWorkspaceKeys) registry.set(detailOverlayFor(workspaceID), null);
  for (const workspaceID of memberWorkspaceKeys) {
    registry.set(memberRowsFor(workspaceID), new Map());
    registry.set(auditExtraFor(workspaceID), emptyAuditExtra);
  }
};
registerSessionReset(resetWorkspaceSessionState);
