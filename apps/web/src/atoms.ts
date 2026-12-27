import { Effect, Schema } from "effect";
import { InvestigationView, type View } from "./investigation.ts";
import { whenSignedIn, withSession } from "./auth-atoms.ts";
import { fetchStatus, requestJson, type Status } from "./api.ts";
import { mutateJson } from "./workspace-api.ts";
import { AsyncResult, Atom } from "effect/reactivity";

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
