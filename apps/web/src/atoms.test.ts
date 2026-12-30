import assert from "node:assert/strict";
import { test } from "node:test";
import { AtomRegistry } from "effect/reactivity";
import { connectionAtom, statusAtom } from "./app-atoms.ts";

const healthy = { service: "SignalOps", database: "connected", status: "operational" };

test("connection atom loads, shares its request, and refreshes", async (t) => {
  const fetch = t.mock.method(globalThis, "fetch", async () => Response.json(healthy));
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(connectionAtom);
  assert.equal(registry.get(connectionAtom).state, "loading");
  registry.get(statusAtom);
  await new Promise((resolve) => setTimeout(resolve, 0));
  assert.deepEqual(registry.get(connectionAtom), { state: "connected", data: healthy });
  assert.equal(fetch.mock.callCount(), 1);
  registry.refresh(statusAtom);
  assert.equal(registry.get(connectionAtom).state, "loading");
  await new Promise((resolve) => setTimeout(resolve, 0));
  assert.equal(registry.get(connectionAtom).state, "connected");
  assert.equal(fetch.mock.callCount(), 2);
});

test("connection atom exposes errors and recovers on refresh", async (t) => {
  const fetch = t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 503 }));
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(connectionAtom);
  await new Promise((resolve) => setTimeout(resolve, 0));
  assert.equal(registry.get(connectionAtom).state, "error");
  fetch.mock.mockImplementation(async () => Response.json(healthy));
  registry.refresh(statusAtom);
  await new Promise((resolve) => setTimeout(resolve, 0));
  assert.equal(registry.get(connectionAtom).state, "connected");
});

test("disposing the registry aborts an in-flight request", (t) => {
  let signal: AbortSignal | null | undefined;
  t.mock.method(globalThis, "fetch", (_input: unknown, init: RequestInit) => {
    signal = init.signal;
    return new Promise<Response>(() => {});
  });
  const registry = AtomRegistry.make();
  registry.mount(statusAtom);
  assert.equal(signal?.aborted, false);
  registry.dispose();
  assert.equal(signal?.aborted, true);
});
