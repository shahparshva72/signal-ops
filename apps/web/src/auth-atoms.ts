import { Effect } from "effect";
import { AsyncResult, Atom, AtomRegistry } from "effect/reactivity";
import {
  ApiError,
  fetchAuthConfig,
  fetchInstallations,
  fetchRepositories,
  fetchSession,
  fetchSessions,
  mutate,
} from "./auth-api.ts";

export const sessionAtom = Atom.make(() => fetchSession);
export const authConfigAtom = Atom.make(() => fetchAuthConfig);
export const selectedInstallationAtom = Atom.make<number | null>(null);

/**
 * Runs `load` only for a settled, signed-in session. While the session is
 * loading or refreshing the atom stays waiting (keeping its previous value),
 * and an anonymous session yields an empty list without a request.
 */
const whenSignedIn = <A>(
  get: Atom.AtomContext,
  load: Effect.Effect<ReadonlyArray<A>, ApiError>,
): Effect.Effect<ReadonlyArray<A>, ApiError> =>
  get
    .result(sessionAtom, { suspendOnWaiting: true })
    .pipe(Effect.flatMap((session) => (session === null ? Effect.succeed([]) : load)));

/** Refetches when the tab becomes visible again, e.g. after installing the GitHub App. */
export const installationsAtom = Atom.make((get) => whenSignedIn(get, fetchInstallations)).pipe(
  Atom.refreshOnWindowFocus,
);

/** The chosen installation, falling back to the first one available. */
export const activeInstallationAtom = Atom.make((get) => {
  const selected = get(selectedInstallationAtom);
  return AsyncResult.map(
    get(installationsAtom),
    (installations) =>
      installations.find((item) => item.id === selected)?.id ?? installations[0]?.id,
  );
});

export const repositoriesAtom = Atom.make((get) =>
  whenSignedIn(
    get,
    get
      .result(activeInstallationAtom, { suspendOnWaiting: true })
      .pipe(
        Effect.flatMap((id) => (id === undefined ? Effect.succeed([]) : fetchRepositories(id))),
      ),
  ),
);

export const sessionsAtom = Atom.make((get) => whenSignedIn(get, fetchSessions));

/**
 * Runs an authenticated mutation with the current CSRF token. A 401 means the
 * session ended elsewhere, so the session atom is refreshed to show sign-in.
 *
 * Mutations talk to the registry rather than the fn context: a context is
 * disposed as soon as its atom is written again, which would silently drop
 * the follow-up writes of a concurrent call that is still in flight.
 */
const withSession = <A>(
  registry: AtomRegistry.AtomRegistry,
  use: (csrf: string) => Effect.Effect<A, ApiError>,
) =>
  AtomRegistry.getResult(registry, sessionAtom).pipe(
    Effect.flatMap((session) =>
      session === null
        ? Effect.fail(new ApiError({ status: 401, code: "unauthorized" }))
        : use(session.csrf_token),
    ),
    Effect.tapError((error) =>
      error.status === 401 ? Effect.sync(() => registry.refresh(sessionAtom)) : Effect.void,
    ),
  );

/**
 * Optimistic per-repository state layered over the fetched list. `selected`
 * is what the row should display: the requested value while pending and once
 * saved, or the reverted value after a failure.
 */
export type RepositoryRow = {
  readonly selected: boolean;
  readonly status: "pending" | "saved" | "failed";
  readonly code?: string;
};

export const repositoryRowsAtom = Atom.make<ReadonlyMap<number, RepositoryRow>>(new Map());

type Toggle = { id: number; installationID: number; selected: boolean };

/** Concurrent so toggling one repository never cancels or blocks another. */
export const toggleRepositoryAtom = Atom.fn<Toggle>()(
  ({ id, installationID, selected }, { registry }) => {
    const setRow = (row: RepositoryRow) =>
      Effect.sync(() =>
        registry.set(repositoryRowsAtom, new Map(registry.get(repositoryRowsAtom)).set(id, row)),
      );
    return setRow({ selected, status: "pending" }).pipe(
      Effect.andThen(
        withSession(registry, (csrf) =>
          mutate(
            `/api/auth/github/repositories/${id}`,
            selected ? "PUT" : "DELETE",
            csrf,
            selected ? { installation_id: installationID } : undefined,
          ),
        ),
      ),
      Effect.andThen(setRow({ selected, status: "saved" })),
      Effect.tapError((error) =>
        setRow({ selected: !selected, status: "failed", code: error.code }),
      ),
    );
  },
  { concurrent: true },
);

const signOut = (path: string) =>
  Atom.fn<void>()((_, { registry }) =>
    withSession(registry, (csrf) => mutate(path, "POST", csrf)).pipe(
      Effect.andThen(
        Effect.sync(() => {
          registry.set(selectedInstallationAtom, null);
          registry.set(repositoryRowsAtom, new Map());
          registry.refresh(sessionAtom);
        }),
      ),
    ),
  );

export const logoutAtom = signOut("/api/auth/logout");
export const logoutAllAtom = signOut("/api/auth/logout-all");

export const revokeSessionAtom = Atom.fn<{ id: string; current: boolean }>()(
  ({ id, current }, { registry }) =>
    withSession(registry, (csrf) =>
      mutate(`/api/auth/sessions/${encodeURIComponent(id)}`, "DELETE", csrf),
    ).pipe(
      Effect.andThen(
        Effect.sync(() => {
          registry.refresh(sessionsAtom);
          if (current) registry.refresh(sessionAtom);
        }),
      ),
    ),
);
