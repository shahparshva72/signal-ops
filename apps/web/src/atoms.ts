import { Incidents, type Board } from "./incidents.ts";
import { Effect, Schema } from "effect";
import { InvestigationView, type View } from "./investigation.ts";
import { whenSignedIn, withSession } from "./auth-atoms.ts";
import { fetchStatus, requestJson, type Status } from "./api.ts";
import { mutateJson } from "./workspace-api.ts";
import { AsyncResult, Atom, type AtomRegistry } from "effect/reactivity";
import { readTheme, type Theme } from "./theme.ts";

export const themeAtom = Atom.make<Theme>(
  readTheme(() => (typeof window === "undefined" ? undefined : window.localStorage)),
).pipe(Atom.keepAlive);

export const statusAtom = Atom.make(() => fetchStatus);

type Connection = { state: "loading" } | { state: "connected"; data: Status } | { state: "error" };

const loading: Connection = { state: "loading" };

export const connectionAtom = Atom.make((get): Connection => {
  const result = get(statusAtom);
  if (result.waiting) return loading;
  return AsyncResult.match(result, {
    onInitial: () => loading,
    onSuccess: ({ value }): Connection => ({ state: "connected", data: value }),
    onFailure: (): Connection => ({ state: "error" }),
  });
});

// Scope private history to both the signal URL and the signed-in requester.
export const investigationsFor = Atom.family((key: string) =>
  Atom.make((get) =>
    whenSignedIn<View | null>(get, requestJson(InvestigationView, key.split("#")[0]!), null),
  ).pipe(Atom.refreshOnWindowFocus),
);
export const investigateFor = Atom.family((key: string) =>
  Atom.fn<{ method: "PUT" | "POST"; body?: unknown }>()(({ method, body }, { registry }) =>
    withSession(registry, (csrf) =>
      mutateJson(Schema.Struct({ id: Schema.String }), key.split("#")[0]!, method, csrf, body),
    ).pipe(Effect.tap(() => Effect.sync(() => registry.refresh(investigationsFor(key))))),
  ),
);

const incidentPath = (ws: string) => "/api/workspaces/" + encodeURIComponent(ws) + "/incidents";
export const incidentBoardFor = Atom.family((ws: string) =>
  Atom.make((get) =>
    whenSignedIn<Board | null>(get, requestJson(Incidents, incidentPath(ws)), null),
  ).pipe(Atom.refreshOnWindowFocus),
);
export const editIncidentFor = Atom.family((ws: string) =>
  Atom.fn<Record<string, unknown>>()((body, { registry }) =>
    withSession(registry, (csrf) =>
      mutateJson(Schema.Struct({ id: Schema.String }), incidentPath(ws), "POST", csrf, body),
    ).pipe(Effect.tap(() => Effect.sync(() => registry.refresh(incidentBoardFor(ws))))),
  ),
);

// Keyed by the private history key plus run and provider, so one draft's result never shows on another.
const issuePath = (key: string) => {
  const [scope, , run] = key.split("#");
  return scope!.split("/signals/")[0] + "/investigations/" + encodeURIComponent(run!) + "/issues";
};
// Refresh after failures too: a refusal often means the list of publications changed.
const refreshIssues = (registry: AtomRegistry.AtomRegistry, key: string) =>
  Effect.sync(() => registry.refresh(investigationsFor(key.split("#").slice(0, 2).join("#"))));
export const publishIssueFor = Atom.family((key: string) =>
  Atom.fn<Record<string, unknown>>()((body, { registry }) =>
    withSession(registry, (csrf) =>
      mutateJson(Schema.Struct({ url: Schema.String }), issuePath(key), "POST", csrf, body),
    ).pipe(Effect.ensuring(refreshIssues(registry, key))),
  ),
);
export const releaseIssueFor = Atom.family((key: string) =>
  Atom.fn<Record<string, unknown>>()((body, { registry }) =>
    withSession(registry, (csrf) =>
      mutateJson(Schema.Struct({ id: Schema.String }), issuePath(key), "DELETE", csrf, body),
    ).pipe(Effect.ensuring(refreshIssues(registry, key))),
  ),
);
