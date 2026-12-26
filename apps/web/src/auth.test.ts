import assert from "node:assert/strict";
import { test } from "node:test";
import { Effect } from "effect";
import { AtomRegistry } from "effect/reactivity";
import { fetchSession, mutate } from "./auth-api.ts";
import {
  installationsAtom,
  logoutAtom,
  repositoriesAtom,
  repositoryRowsAtom,
  sessionAtom,
  toggleRepositoryAtom,
} from "./auth-atoms.ts";
import { describeProblem } from "./auth-messages.ts";

const session = {
  user: { id: "user-1", name: "Operator", login: "operator", github_id: 123 },
  csrf_token: "csrf",
};
const tick = () => new Promise((resolve) => setTimeout(resolve, 0));

test("only a 401 becomes an anonymous session", async (t) => {
  const fetch = t.mock.method(globalThis, "fetch", async () =>
    Response.json({ error: "unauthorized" }, { status: 401 }),
  );
  assert.equal(await Effect.runPromise(fetchSession), null);
  fetch.mock.mockImplementation(async () =>
    Response.json({ error: "database_unavailable" }, { status: 503 }),
  );
  await assert.rejects(Effect.runPromise(fetchSession));
});

test("validates user responses and keeps credentials same-origin", async (t) => {
  const fetch = t.mock.method(globalThis, "fetch", async (_input: unknown, init: RequestInit) => {
    assert.equal(init.credentials, "same-origin");
    return Response.json(session);
  });
  assert.deepEqual(await Effect.runPromise(fetchSession), session);
  fetch.mock.mockImplementation(async () => Response.json({ user: { id: "user-1" } }));
  await assert.rejects(Effect.runPromise(fetchSession));
});

test("mutations send the CSRF header and request body", async (t) => {
  t.mock.method(globalThis, "fetch", async (_input: unknown, init: RequestInit) => {
    assert.equal(init.method, "PUT");
    assert.equal(new Headers(init.headers).get("X-CSRF-Token"), "csrf");
    assert.equal(init.body, '{"installation_id":42}');
    return new Response(null, { status: 204 });
  });
  await Effect.runPromise(
    mutate("/api/auth/github/repositories/99", "PUT", "csrf", {
      installation_id: 42,
    }),
  );
});

test("logout clears user-scoped repository state", async (t) => {
  let signedIn = true;
  t.mock.method(globalThis, "fetch", async (input: string | URL | Request, init?: RequestInit) => {
    const path = String(input);
    if (path === "/api/auth/me")
      return signedIn
        ? Response.json(session)
        : Response.json({ error: "unauthorized" }, { status: 401 });
    if (path === "/api/auth/github/installations")
      return Response.json([{ id: 42, account: { login: "team" } }]);
    if (path.startsWith("/api/auth/github/repositories"))
      return Response.json([
        { id: 99, installation_id: 42, full_name: "team/service", private: true, selected: true },
      ]);
    if (path === "/api/auth/logout") {
      assert.equal(new Headers(init?.headers).get("X-CSRF-Token"), "csrf");
      signedIn = false;
      return new Response(null, { status: 204 });
    }
    throw new Error("unexpected request");
  });
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(sessionAtom);
  registry.mount(installationsAtom);
  registry.mount(repositoriesAtom);
  registry.mount(logoutAtom);
  await tick();
  await tick();
  const before = registry.get(repositoriesAtom);
  assert.equal(before._tag, "Success");
  if (before._tag === "Success") assert.equal(before.value.length, 1);
  registry.set(repositoryRowsAtom, new Map([[99, { selected: false, status: "saved" }]]));
  registry.set(logoutAtom, undefined);
  await tick();
  await tick();
  const auth = registry.get(sessionAtom);
  assert.equal(auth._tag, "Success");
  if (auth._tag === "Success") assert.equal(auth.value, null);
  const after = registry.get(repositoriesAtom);
  assert.equal(after._tag, "Success");
  if (after._tag === "Success") assert.deepEqual(after.value, []);
  assert.equal(registry.get(repositoryRowsAtom).size, 0);
});

test("toggling a repository is optimistic and reverts on failure", async (t) => {
  let release: (response: Response) => void = () => {};
  t.mock.method(globalThis, "fetch", (input: string | URL | Request) => {
    if (String(input) === "/api/auth/me") return Promise.resolve(Response.json(session));
    return new Promise<Response>((resolve) => {
      release = resolve;
    });
  });
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(sessionAtom);
  registry.mount(repositoryRowsAtom);
  registry.mount(toggleRepositoryAtom);
  await tick();

  registry.set(toggleRepositoryAtom, { id: 99, installationID: 42, selected: true });
  await tick();
  assert.deepEqual(registry.get(repositoryRowsAtom).get(99), { selected: true, status: "pending" });
  release(new Response(null, { status: 204 }));
  await tick();
  assert.deepEqual(registry.get(repositoryRowsAtom).get(99), { selected: true, status: "saved" });

  registry.set(toggleRepositoryAtom, { id: 99, installationID: 42, selected: false });
  await tick();
  release(Response.json({ error: "rate_limited" }, { status: 429 }));
  await tick();
  assert.deepEqual(registry.get(repositoryRowsAtom).get(99), {
    selected: true,
    status: "failed",
    code: "rate_limited",
  });
});

test("toggling one repository does not cancel another", async (t) => {
  const pending = new Map<string, (response: Response) => void>();
  t.mock.method(globalThis, "fetch", (input: string | URL | Request) => {
    if (String(input) === "/api/auth/me") return Promise.resolve(Response.json(session));
    return new Promise<Response>((resolve) => pending.set(String(input), resolve));
  });
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(sessionAtom);
  registry.mount(repositoryRowsAtom);
  registry.mount(toggleRepositoryAtom);
  await tick();
  registry.set(toggleRepositoryAtom, { id: 1, installationID: 42, selected: true });
  registry.set(toggleRepositoryAtom, { id: 2, installationID: 42, selected: true });
  await tick();
  for (const resolve of pending.values()) resolve(new Response(null, { status: 204 }));
  await tick();
  assert.equal(registry.get(repositoryRowsAtom).get(1)?.status, "saved");
  assert.equal(registry.get(repositoryRowsAtom).get(2)?.status, "saved");
});

test("only reauthorization problems suggest signing in again", () => {
  assert.equal(describeProblem("github_reauthorization_required").reauthorize, true);
  assert.equal(describeProblem("rate_limited").reauthorize, false);
  assert.equal(describeProblem("something_new").reauthorize, false);
  assert.equal(describeProblem(undefined).reauthorize, false);
});

test("anonymous users do not load installations", async (t) => {
  const fetch = t.mock.method(globalThis, "fetch", async () =>
    Response.json({ error: "unauthorized" }, { status: 401 }),
  );
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(repositoriesAtom);
  await tick();
  assert.equal(fetch.mock.callCount(), 1);
});

test("refreshing installations refetches them", async (t) => {
  let requests = 0;
  t.mock.method(globalThis, "fetch", async (input: string | URL | Request) => {
    if (String(input) === "/api/auth/me") return Response.json(session);
    requests++;
    return Response.json([]);
  });
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(installationsAtom);
  await tick();
  await tick();
  assert.equal(requests, 1);
  registry.refresh(installationsAtom);
  await tick();
  assert.equal(requests, 2);
});
