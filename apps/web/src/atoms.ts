import { AsyncResult, Atom } from "effect/reactivity";
import { fetchStatus } from "./api.ts";
import type { Status } from "./api.ts";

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
