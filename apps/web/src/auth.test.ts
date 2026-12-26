import assert from "node:assert/strict";
import { test } from "node:test";
import { Effect } from "effect";
import { AtomRegistry } from "effect/reactivity";
import { fetchSession, mutate } from "./auth-api.ts";
import { logoutAtom, sessionAtom, sessionsAtom } from "./auth-atoms.ts";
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
    mutate("/api/auth/github/repositories/99", "PUT", "csrf", { installation_id: 42 }),
  );
});

test("logout refreshes the session and session-scoped lists become empty", async (t) => {
  let signedIn = true;
  t.mock.method(globalThis, "fetch", async (input: string | URL | Request, init?: RequestInit) => {
    const path = String(input);
    if (path === "/api/auth/me") {
      return signedIn
        ? Response.json(session)
        : Response.json({ error: "unauthorized" }, { status: 401 });
    }
    if (path === "/api/auth/sessions") {
      return Response.json([
        {
          id: "session-1",
          created_at: "2026-01-01T00:00:00Z",
          last_seen_at: "2026-01-01T00:00:00Z",
          expires_at: "2026-01-02T00:00:00Z",
          current: true,
        },
      ]);
    }
    if (path === "/api/auth/logout") {
      assert.equal(new Headers(init?.headers).get("X-CSRF-Token"), "csrf");
      signedIn = false;
      return new Response(null, { status: 204 });
    }
    throw new Error(`unexpected request ${path}`);
  });
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(sessionAtom);
  registry.mount(sessionsAtom);
  registry.mount(logoutAtom);
  await tick();
  await tick();
  assert.equal(registry.get(sessionsAtom)._tag, "Success");
  registry.set(logoutAtom, undefined);
  await tick();
  await tick();
  const auth = registry.get(sessionAtom);
  assert.equal(auth._tag, "Success");
  if (auth._tag === "Success") assert.equal(auth.value, null);
  const sessions = registry.get(sessionsAtom);
  assert.equal(sessions._tag, "Success");
  if (sessions._tag === "Success") assert.deepEqual(sessions.value, []);
});

test("problem copy covers workspace errors without reauthorization", () => {
  assert.equal(describeProblem("github_reauthorization_required").reauthorize, true);
  for (const code of [
    "last_owner",
    "already_member",
    "user_not_found",
    "insufficient_role",
    "workspace_not_found",
    "confirmation_mismatch",
    "invalid_name",
    "invalid_description",
    "invalid_request",
    "invalid_role",
    "invalid_username",
    "slug_unavailable",
    "database_unavailable",
    "member_not_found",
    "repository_not_found",
  ]) {
    assert.notEqual(describeProblem(code).message, "That could not be completed. Try again.", code);
    assert.equal(describeProblem(code).reauthorize, false, code);
  }
  assert.equal(describeProblem(undefined).reauthorize, false);
});
