import assert from "node:assert/strict";
import { test } from "node:test";
import { Effect, Fiber } from "effect";
import { fetchStatus } from "./api.ts";

test("decodes a healthy API response", async (t) => {
  const data = { service: "SignalOps", database: "connected", status: "operational" };
  t.mock.method(globalThis, "fetch", async () => Response.json(data));
  assert.deepEqual(await Effect.runPromise(fetchStatus), data);
});

test("rejects a malformed API response", async (t) => {
  t.mock.method(globalThis, "fetch", async () => Response.json({ status: "operational" }));
  await assert.rejects(Effect.runPromise(fetchStatus));
});

test("rejects an unavailable API", async (t) => {
  t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 503 }));
  await assert.rejects(Effect.runPromise(fetchStatus));
});

test("interrupting the request aborts fetch", async (t) => {
  let signal: AbortSignal | null | undefined;
  t.mock.method(globalThis, "fetch", (_input: unknown, init: RequestInit) => {
    signal = init.signal;
    return new Promise<Response>(() => {});
  });
  const fiber = Effect.runFork(fetchStatus);
  await new Promise((resolve) => setTimeout(resolve, 0));
  assert.equal(signal?.aborted, false);
  await Effect.runPromise(Fiber.interrupt(fiber));
  assert.equal(signal?.aborted, true);
});
