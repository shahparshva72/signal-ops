import { Effect } from "effect";
import { Atom, AtomRegistry } from "effect/reactivity";
import { ApiError, fetchAuthConfig, fetchSession, fetchSessions, mutate } from "./auth-api.ts";

export const sessionAtom = Atom.make(() => fetchSession);
export const authConfigAtom = Atom.make(() => fetchAuthConfig);

/**
 * Runs `load` only for a settled, signed-in session. While the session is
 * loading or refreshing the atom stays waiting, and an anonymous session
 * yields `anonymous` without a request.
 */
export const whenSignedIn = <A>(
  get: Atom.AtomContext,
  load: Effect.Effect<A, ApiError>,
  anonymous: A,
): Effect.Effect<A, ApiError> =>
  get
    .result(sessionAtom, { suspendOnWaiting: true })
    .pipe(Effect.flatMap((session) => (session === null ? Effect.succeed(anonymous) : load)));

export const sessionsAtom = Atom.make((get) => whenSignedIn(get, fetchSessions, []));

/**
 * Runs an authenticated mutation with the current CSRF token. A 401 means the
 * session ended elsewhere, so the session atom is refreshed to show sign-in.
 *
 * Mutations talk to the registry rather than the fn context: a context is
 * disposed as soon as its atom is written again, which would silently drop
 * the follow-up writes of a concurrent call that is still in flight.
 */
export const withSession = <A>(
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

type SessionReset = (registry: AtomRegistry.AtomRegistry) => void;
const sessionResets: Array<SessionReset> = [];

/** Workspace state registers here so auth never imports workspace modules. */
export const registerSessionReset = (reset: SessionReset) => {
  sessionResets.push(reset);
};

const resetSessionState = (registry: AtomRegistry.AtomRegistry) => {
  for (const reset of sessionResets) reset(registry);
};

const signOut = (path: string) =>
  Atom.fn<void>()((_, { registry }) =>
    withSession(registry, (csrf) => mutate(path, "POST", csrf)).pipe(
      Effect.andThen(
        Effect.sync(() => {
          resetSessionState(registry);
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
