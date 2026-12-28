import assert from "node:assert/strict";
import { test } from "node:test";
import type { TestContext } from "node:test";
import { Effect, Schema } from "effect";
import { AtomRegistry } from "effect/reactivity";
import type { AsyncResult } from "effect/reactivity";
import { logoutAtom, sessionAtom } from "./auth-atoms.ts";
import { describeAuditEvent } from "./audit-events.ts";
import { can } from "./workspace-permissions.ts";
import {
  activeWorkspaceAtom,
  addMemberAtom,
  changeMemberRoleAtom,
  detailOverlayFor,
  loadMoreAuditAtom,
  memberRowsFor,
  mutateRepositoryAtom,
  repositoryRowsFor,
  refreshWorkspaceAuditAtom,
  selectedInstallationAtom,
  selectedWorkspaceAtom,
  switchWorkspaceAtom,
  updateWorkspaceAtom,
  workspaceAuditFor,
  workspaceDetailFor,
  workspaceDetailViewFor,
  workspaceMembersFor,
  workspaceRepositoriesFor,
  workspaceListViewAtom,
  workspacesAtom,
  workspacesFor,
} from "./workspace-atoms.ts";
import {
  AuditPage,
  WorkspaceDetail,
  WorkspaceList,
  WorkspaceRepositories,
} from "./workspace-api.ts";

const user = { id: "user-1", name: "Operator", login: "operator", github_id: 123 };
const session = { user, csrf_token: "csrf" };
const otherSession = {
  user: { id: "user-2", name: "Second", login: "second", github_id: 456 },
  csrf_token: "csrf",
};
const tick = () => new Promise((resolve) => setTimeout(resolve, 0));
const settle = async (times = 30) => {
  for (let i = 0; i < times; i++) await tick();
};
const value = <A, E>(result: AsyncResult.AsyncResult<A, E>) =>
  result._tag === "Success" ? result.value : undefined;

const workspace = (id: string, name = id, role: "member" | "admin" | "owner" = "owner") => ({
  id,
  name,
  slug: id,
  description: `About ${name}`,
  role,
  created_at: "2026-01-01T00:00:00Z",
  updated_at: "2026-01-01T00:00:00Z",
});
const detailBody = (id: string, name = id, role: "member" | "admin" | "owner" = "owner") => ({
  ...workspace(id, name, role),
  member_count: 2,
  repository_count: 1,
  owner: { id: user.id, name: user.name, login: user.login },
});
const repositoryBody = {
  id: 99,
  installation_id: 42,
  full_name: "team/service",
  private: true,
  default_branch: "main",
  status: "active",
  created_at: "2026-01-01T00:00:00Z",
  updated_at: "2026-01-01T00:00:00Z",
};
const listBody = (...ids: Array<string>) => ({
  workspaces: ids.map((id) => workspace(id)),
  active_workspace_id: ids[1] ?? ids[0] ?? null,
});

type FetchHandler = (path: string, init?: RequestInit) => Response | Promise<Response>;
const mockFetch = (t: TestContext, handler: FetchHandler) =>
  t.mock.method(globalThis, "fetch", async (input: string | URL | Request, init?: RequestInit) =>
    handler(String(input), init),
  );
const signedIn = (path: string) => {
  if (path === "/api/auth/me") return Response.json(session);
  return null;
};
const decode = <A>(schema: Schema.Decoder<A>, input: unknown) =>
  Schema.decodeUnknownEffect(schema)(input);

test("workspace schemas decode valid responses and reject invalid literals", async () => {
  const list = await Effect.runPromise(decode(WorkspaceList, listBody("a", "b")));
  assert.equal(list.active_workspace_id, "b");
  await assert.rejects(
    Effect.runPromise(
      decode(WorkspaceList, {
        ...listBody("a"),
        workspaces: [{ ...workspace("a"), role: "superuser" }],
      }),
    ),
  );
  await assert.rejects(
    Effect.runPromise(
      decode(WorkspaceRepositories, {
        repositories: [{ ...repositoryBody, status: "unknown" }],
      }),
    ),
  );
  const audit = await Effect.runPromise(
    decode(AuditPage, {
      events: [
        {
          id: 1,
          event_type: "brand_new_event",
          actor: null,
          metadata: { nested: { ok: true } },
          created_at: "2026-01-01T00:00:00Z",
        },
      ],
      next_cursor: null,
    }),
  );
  assert.equal(audit.events[0]?.event_type, "brand_new_event");
});

test("describeAuditEvent renders every known event as a sentence", () => {
  const event = (event_type: string, metadata: Record<string, unknown>) => ({
    id: 1,
    event_type,
    actor: { name: "Operator", login: "operator" },
    metadata,
    created_at: "2026-01-01T00:00:00Z",
  });
  assert.equal(
    describeAuditEvent(event("workspace_created", {})),
    "Operator created this workspace",
  );
  assert.equal(
    describeAuditEvent(event("workspace_updated", {})),
    "Operator updated workspace settings",
  );
  assert.equal(
    describeAuditEvent(event("member_added", { login: "teammate" })),
    "Operator added teammate",
  );
  assert.equal(
    describeAuditEvent(event("member_removed", { login: "teammate" })),
    "Operator removed teammate",
  );
  assert.equal(describeAuditEvent(event("member_left", {})), "Operator left the workspace");
  assert.equal(
    describeAuditEvent(
      event("member_role_changed", { login: "teammate", from: "member", to: "admin" }),
    ),
    "Operator changed teammate from member to admin",
  );
  assert.equal(
    describeAuditEvent(event("ownership_transferred", { to_login: "teammate" })),
    "Operator transferred ownership to teammate",
  );
  assert.equal(
    describeAuditEvent(event("repository_connected", { full_name: "team/api" })),
    "Operator connected team/api",
  );
  assert.equal(
    describeAuditEvent(event("repository_disconnected", { full_name: "team/api" })),
    "Operator disconnected team/api",
  );
  assert.equal(
    describeAuditEvent({
      ...event("repository_access_revoked", {
        full_name: "team/api",
        reason: "installation_suspended",
      }),
      actor: null,
    }),
    "Access to team/api was suspended on GitHub",
  );
  assert.equal(
    describeAuditEvent(
      event("repository_updated", {
        from: { full_name: "team/api", private: true, default_branch: "main" },
        to: { full_name: "team/service", private: true, default_branch: "main" },
      }),
    ),
    "GitHub renamed team/api to team/service",
  );
  assert.equal(
    describeAuditEvent(
      event("repository_updated", {
        from: { full_name: "team/api", private: false, default_branch: "main" },
        to: { full_name: "team/api", private: true, default_branch: "main" },
      }),
    ),
    "team/api is now private on GitHub",
  );
  assert.equal(
    describeAuditEvent(
      event("repository_updated", {
        from: { full_name: "team/api", private: true, default_branch: "main" },
        to: { full_name: "team/api", private: true, default_branch: "release" },
      }),
    ),
    "GitHub changed the default branch of team/api to release",
  );
  assert.equal(
    describeAuditEvent(event("brand_new_event", {})),
    "Operator recorded brand new event",
  );
});

test("active workspace follows override, server preference, then first workspace", async (t) => {
  mockFetch(t, (path) => {
    const anonymous = signedIn(path);
    if (anonymous) return anonymous;
    if (path === "/api/workspaces") return Response.json(listBody("a", "b"));
    throw new Error(`unexpected request ${path}`);
  });
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(activeWorkspaceAtom);
  await settle();
  assert.equal(value(registry.get(activeWorkspaceAtom)), "b");
  registry.set(selectedWorkspaceAtom, "a");
  await settle();
  assert.equal(value(registry.get(activeWorkspaceAtom)), "a");
  registry.set(selectedWorkspaceAtom, "missing");
  await settle();
  assert.equal(value(registry.get(activeWorkspaceAtom)), "b");
});

test("active workspace falls back to the first row and null for an empty list", async (t) => {
  let list: unknown = {
    workspaces: [workspace("first"), workspace("second")],
    active_workspace_id: "missing",
  };
  mockFetch(t, (path) => {
    const found = signedIn(path);
    if (found) return found;
    if (path === "/api/workspaces") return Response.json(list);
    throw new Error(`unexpected request ${path}`);
  });
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(activeWorkspaceAtom);
  await settle();
  assert.equal(value(registry.get(activeWorkspaceAtom)), "first");
  list = { workspaces: [], active_workspace_id: null };
  registry.refresh(workspacesFor(user.id));
  await settle();
  assert.equal(value(registry.get(activeWorkspaceAtom)), null);
});

test("refreshing workspacesAtom retries the failed session family entry", async (t) => {
  let requests = 0;
  mockFetch(t, (path) => {
    const found = signedIn(path);
    if (found) return found;
    if (path === "/api/workspaces") {
      requests += 1;
      return requests === 1
        ? Response.json({ error: "database_unavailable" }, { status: 503 })
        : Response.json(listBody("a"));
    }
    throw new Error(`unexpected request ${path}`);
  });
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(workspacesAtom);
  await settle();
  assert.equal(registry.get(workspacesAtom)._tag, "Failure");
  assert.equal(requests, 1);
  registry.refresh(workspacesAtom);
  await settle();
  assert.equal(requests, 2);
  assert.equal(value(registry.get(workspacesAtom))?.workspaces[0]?.id, "a");
});

test("switching is serialized and a superseded queued target is never sent", async (t) => {
  const requested: Array<string> = [];
  const pending = new Map<string, (response: Response) => void>();
  mockFetch(t, (path, init) => {
    const found = signedIn(path);
    if (found) return found;
    if (path === "/api/workspaces") return Response.json(listBody("a", "b", "c"));
    if (path === "/api/auth/active-workspace") {
      const body = JSON.parse(String(init?.body)) as { workspace_id: string };
      requested.push(body.workspace_id);
      return new Promise<Response>((resolve) => pending.set(body.workspace_id, resolve));
    }
    throw new Error(`unexpected request ${path}`);
  });
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(activeWorkspaceAtom);
  registry.mount(switchWorkspaceAtom);
  await settle();

  registry.set(switchWorkspaceAtom, { workspaceID: "a" });
  await settle(2);
  assert.deepEqual(requested, ["a"]);
  assert.equal(registry.get(selectedWorkspaceAtom), "a");

  registry.set(switchWorkspaceAtom, { workspaceID: "b" });
  registry.set(switchWorkspaceAtom, { workspaceID: "c" });
  await settle(4);
  assert.deepEqual(requested, ["a"]);
  assert.equal(registry.get(selectedWorkspaceAtom), "c");

  pending.get("a")?.(new Response(null, { status: 204 }));
  await settle(10);
  assert.deepEqual(requested, ["a", "c"]);
  pending.get("c")?.(new Response(null, { status: 204 }));
  await settle(8);
  assert.equal(registry.get(selectedWorkspaceAtom), "c");

  registry.set(switchWorkspaceAtom, { workspaceID: "a" });
  await settle(4);
  assert.deepEqual(requested, ["a", "c", "a"]);
  pending.set("a-failure", pending.get("a") ?? (() => {}));
  pending.get("a")?.(Response.json({ error: "database_unavailable" }, { status: 503 }));
  await settle(8);
  assert.equal(registry.get(selectedWorkspaceAtom), null);
});

test("anonymous sessions make no workspace requests", async (t) => {
  const fetch = mockFetch(t, () => Response.json({ error: "unauthorized" }, { status: 401 }));
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(workspacesAtom);
  registry.mount(workspaceDetailFor("a"));
  registry.mount(workspaceRepositoriesFor("a"));
  await settle();
  assert.equal(fetch.mock.callCount(), 1);
  assert.equal(registry.get(workspaceDetailFor("a"))._tag, "Failure");
  const list = registry.get(workspacesAtom);
  assert.equal(list._tag, "Success");
  if (list._tag === "Success") assert.equal(list.value, null);
});

test("a session user change cannot expose the previous user's workspace list", async (t) => {
  let current = session;
  mockFetch(t, (path) => {
    if (path === "/api/auth/me") return Response.json(current);
    if (path === "/api/workspaces") {
      return Response.json({
        workspaces: [workspace(current.user.id === "user-1" ? "first-user" : "second-user")],
        active_workspace_id: null,
      });
    }
    throw new Error(`unexpected request ${path}`);
  });
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(workspacesAtom);
  await settle();
  assert.equal(value(registry.get(workspacesAtom))?.workspaces[0]?.id, "first-user");
  current = otherSession;
  registry.refresh(sessionAtom);
  await settle(8);
  assert.equal(value(registry.get(workspacesAtom))?.workspaces[0]?.id, "second-user");
});

test("logout clears selected workspace, installation, and optimistic rows", async (t) => {
  let signedInNow = true;
  mockFetch(t, (path) => {
    if (path === "/api/auth/me") {
      return signedInNow
        ? Response.json(session)
        : Response.json({ error: "unauthorized" }, { status: 401 });
    }
    if (path === "/api/workspaces") return Response.json(listBody("a"));
    if (path === "/api/auth/logout") {
      signedInNow = false;
      return new Response(null, { status: 204 });
    }
    throw new Error(`unexpected request ${path}`);
  });
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(workspacesAtom);
  registry.mount(logoutAtom);
  await settle();
  registry.set(selectedWorkspaceAtom, "a");
  registry.set(selectedInstallationAtom, 42);
  registry.set(repositoryRowsFor("a"), new Map([[99, { connected: true, status: "saved" }]]));
  registry.set(logoutAtom, undefined);
  await settle();
  assert.equal(registry.get(selectedWorkspaceAtom), null);
  assert.equal(registry.get(selectedInstallationAtom), null);
  assert.equal(registry.get(repositoryRowsFor("a")).size, 0);
});

test("a late response for workspace A never appears in workspace B", async (t) => {
  let releaseA: (response: Response) => void = () => {};
  mockFetch(t, (path) => {
    const found = signedIn(path);
    if (found) return found;
    if (path === "/api/workspaces/a") {
      return new Promise<Response>((resolve) => {
        releaseA = resolve;
      });
    }
    if (path === "/api/workspaces/b") return Response.json(detailBody("b"));
    throw new Error(`unexpected request ${path}`);
  });
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(workspaceDetailFor("a"));
  await settle();
  registry.mount(workspaceDetailFor("b"));
  registry.set(selectedWorkspaceAtom, "b");
  await settle();
  assert.equal(value(registry.get(workspaceDetailFor("b")))?.id, "b");
  releaseA(Response.json(detailBody("a")));
  await settle();
  assert.equal(value(registry.get(workspaceDetailFor("a")))?.id, "a");
  assert.equal(value(registry.get(workspaceDetailFor("b")))?.id, "b");
});

test("a mutation started in A refreshes only A after switching to B", async (t) => {
  const requests: Array<string> = [];
  let releasePatch: (response: Response) => void = () => {};
  mockFetch(t, (path, init) => {
    const found = signedIn(path);
    if (found) return found;
    requests.push(`${init?.method ?? "GET"} ${path}`);
    if (path === "/api/workspaces/a" && init?.method === "PATCH") {
      return new Promise<Response>((resolve) => {
        releasePatch = resolve;
      });
    }
    if (path === "/api/workspaces/a") return Response.json(detailBody("a"));
    if (path === "/api/workspaces/a/audit-events?limit=20") {
      return Response.json({ events: [], next_cursor: null });
    }
    throw new Error(`unexpected request ${path}`);
  });
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(workspaceDetailFor("a"));
  registry.mount(updateWorkspaceAtom("a"));
  await settle();
  registry.set(updateWorkspaceAtom("a"), { description: "new" });
  await settle();
  registry.set(selectedWorkspaceAtom, "b");
  releasePatch(Response.json(detailBody("a")));
  await settle(8);
  assert.ok(requests.some((entry) => entry === "GET /api/workspaces/a"));
  assert.ok(!requests.some((entry) => entry.includes("/api/workspaces/b")));
});

test("member loading loops every cursor page", async (t) => {
  const member = (id: string) => ({
    user_id: id,
    name: id,
    login: id,
    role: "member",
    active: true,
    joined_at: "2026-01-01T00:00:00Z",
  });
  mockFetch(t, (path) => {
    const found = signedIn(path);
    if (found) return found;
    if (path === "/api/workspaces/a/members?limit=100") {
      return Response.json({ members: [member("one")], next_cursor: "next" });
    }
    if (path === "/api/workspaces/a/members?limit=100&cursor=next") {
      return Response.json({ members: [member("two")], next_cursor: null });
    }
    throw new Error(`unexpected request ${path}`);
  });
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(workspaceMembersFor("a"));
  await settle();
  assert.deepEqual(
    value(registry.get(workspaceMembersFor("a")))?.map((item) => item.user_id),
    ["one", "two"],
  );
});

test("mutation result atoms are isolated by workspace", async (t) => {
  mockFetch(t, (path, init) => {
    const found = signedIn(path);
    if (found) return found;
    if (path === "/api/workspaces/a/members" && init?.method === "POST") {
      return Response.json({ error: "already_member" }, { status: 409 });
    }
    throw new Error(`unexpected request ${path}`);
  });
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(addMemberAtom("a"));
  registry.mount(addMemberAtom("b"));
  await settle();
  registry.set(addMemberAtom("a"), { username: "teammate", role: "member" });
  await settle();
  assert.equal(registry.get(addMemberAtom("a"))._tag, "Failure");
  assert.equal(registry.get(addMemberAtom("b"))._tag, "Initial");
});

test("overlapping member role changes both settle independently", async (t) => {
  const memberBody = (id: string, role: "member" | "admin") => ({
    user_id: id,
    name: id,
    login: id,
    role,
    active: true,
    joined_at: "2026-01-01T00:00:00Z",
  });
  const releases = new Map<string, (response: Response) => void>();
  mockFetch(t, (path, init) => {
    const found = signedIn(path);
    if (found) return found;
    for (const id of ["one", "two"]) {
      if (path === `/api/workspaces/a/members/${id}` && init?.method === "PATCH") {
        const role = (JSON.parse(String(init.body)) as { role: "member" | "admin" }).role;
        return new Promise<Response>((resolve) =>
          releases.set(id, () => resolve(Response.json(memberBody(id, role)))),
        );
      }
    }
    if (path === "/api/workspaces/a") return Response.json(detailBody("a"));
    if (path === "/api/workspaces/a/members?limit=100")
      return Response.json({ members: [], next_cursor: null });
    if (path === "/api/workspaces/a/audit-events?limit=20")
      return Response.json({ events: [], next_cursor: null });
    if (path === "/api/workspaces") return Response.json(listBody("a"));
    throw new Error(`unexpected request ${path}`);
  });
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(memberRowsFor("a"));
  registry.mount(changeMemberRoleAtom);
  await settle();
  registry.set(changeMemberRoleAtom, { workspaceID: "a", userID: "one", role: "admin" });
  registry.set(changeMemberRoleAtom, { workspaceID: "a", userID: "two", role: "admin" });
  await settle(4);
  assert.equal(releases.size, 2);
  assert.equal(registry.get(memberRowsFor("a")).get("one")?.status, "pending");
  assert.equal(registry.get(memberRowsFor("a")).get("two")?.status, "pending");
  releases.get("two")?.(Response.json(memberBody("two", "admin")));
  releases.get("one")?.(Response.json(memberBody("one", "admin")));
  await settle(10);
  assert.equal(registry.get(memberRowsFor("a")).has("one"), false);
  assert.equal(registry.get(memberRowsFor("a")).has("two"), false);
});

test("retrying an audit failure refetches its source without refreshing another workspace", async (t) => {
  let available = false;
  const requests = { a: 0, b: 0 };
  mockFetch(t, (path) => {
    const found = signedIn(path);
    if (found) return found;
    if (path === "/api/workspaces/a/audit-events?limit=20") {
      requests.a++;
      return available
        ? Response.json({ events: [], next_cursor: null })
        : Response.json({ error: "unavailable" }, { status: 503 });
    }
    if (path === "/api/workspaces/b/audit-events?limit=20") {
      requests.b++;
      return Response.json({ events: [], next_cursor: null });
    }
    throw new Error(`unexpected request ${path}`);
  });
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(workspaceAuditFor("a"));
  registry.mount(workspaceAuditFor("b"));
  await settle();
  assert.equal(registry.get(workspaceAuditFor("a"))._tag, "Failure");
  available = true;
  registry.set(refreshWorkspaceAuditAtom, { workspaceID: "a" });
  await settle();
  assert.equal(registry.get(workspaceAuditFor("a"))._tag, "Success");
  assert.deepEqual(requests, { a: 2, b: 1 });
});

test("audit load more appends the next page", async (t) => {
  const event = (id: number) => ({
    id,
    event_type: "workspace_updated",
    actor: { name: "Operator", login: "operator" },
    metadata: {},
    created_at: "2026-01-01T00:00:00Z",
  });
  mockFetch(t, (path) => {
    const found = signedIn(path);
    if (found) return found;
    if (path === "/api/workspaces/a/audit-events?limit=20") {
      return Response.json({ events: [event(2)], next_cursor: "next" });
    }
    if (path === "/api/workspaces/a/audit-events?limit=20&cursor=next") {
      return Response.json({ events: [event(1)], next_cursor: null });
    }
    throw new Error(`unexpected request ${path}`);
  });
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(workspaceAuditFor("a"));
  registry.mount(loadMoreAuditAtom);
  await settle();
  assert.deepEqual(
    value(registry.get(workspaceAuditFor("a")))?.events.map((event) => event.id),
    [2],
  );
  registry.set(loadMoreAuditAtom, { workspaceID: "a" });
  await settle();
  const result = value(registry.get(workspaceAuditFor("a")));
  assert.deepEqual(
    result?.events.map((event) => event.id),
    [2, 1],
  );
  assert.equal(result?.nextCursor, null);
});

test("a late audit page is dropped when the collection was reset while loading", async (t) => {
  const event = (id: number) => ({
    id,
    event_type: "workspace_updated",
    actor: { name: "Operator", login: "operator" },
    metadata: {},
    created_at: "2026-01-01T00:00:00Z",
  });
  const addedMember = {
    user_id: "added",
    name: "Added",
    login: "added",
    role: "member",
    active: true,
    joined_at: "2026-01-01T00:00:00Z",
  };
  let releaseLate: (response: Response) => void = () => {};
  mockFetch(t, (path, init) => {
    const found = signedIn(path);
    if (found) return found;
    if (path === "/api/workspaces/a/audit-events?limit=20")
      return Response.json({ events: [event(2)], next_cursor: "next" });
    if (path === "/api/workspaces/a/audit-events?limit=20&cursor=next") {
      return new Promise<Response>((resolve) => {
        releaseLate = resolve;
      });
    }
    if (path === "/api/workspaces/a/members" && init?.method === "POST")
      return Response.json(addedMember);
    if (path === "/api/workspaces/a") return Response.json(detailBody("a"));
    if (path === "/api/workspaces/a/members?limit=100")
      return Response.json({ members: [addedMember], next_cursor: null });
    if (path === "/api/workspaces") return Response.json(listBody("a"));
    throw new Error(`unexpected request ${path}`);
  });
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(workspaceAuditFor("a"));
  registry.mount(loadMoreAuditAtom);
  registry.mount(addMemberAtom("a"));
  await settle();
  registry.set(loadMoreAuditAtom, { workspaceID: "a" });
  await settle(3);
  assert.equal(value(registry.get(workspaceAuditFor("a")))?.loadingMore, true);
  registry.set(addMemberAtom("a"), { username: "added", role: "member" });
  await settle(8);
  releaseLate(Response.json({ events: [event(1)], next_cursor: null }));
  await settle(8);
  assert.deepEqual(
    value(registry.get(workspaceAuditFor("a")))?.events.map((item) => item.id),
    [2],
  );
  assert.equal(value(registry.get(workspaceAuditFor("a")))?.loadingMore, false);
});

test("repository connect is pending, then saved after the authoritative refetch", async (t) => {
  let connected = false;
  let detailRequests = 0;
  let auditRequests = 0;
  let releaseConnect: (response: Response) => void = () => {};
  mockFetch(t, (path, init) => {
    const found = signedIn(path);
    if (found) return found;
    if (path === "/api/workspaces/a") {
      detailRequests += 1;
      return Response.json(detailBody("a"));
    }
    if (path === "/api/workspaces/a/audit-events?limit=20") {
      auditRequests += 1;
      return Response.json({ events: [], next_cursor: null });
    }
    if (path === "/api/workspaces/a/repositories" && init?.method === "POST") {
      return new Promise<Response>((resolve) => {
        releaseConnect = resolve;
      });
    }
    if (path === "/api/workspaces/a/repositories") {
      return Response.json({ repositories: connected ? [repositoryBody] : [] });
    }
    throw new Error(`unexpected request ${path}`);
  });
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(workspaceRepositoriesFor("a"));
  registry.mount(workspaceDetailFor("a"));
  registry.mount(workspaceAuditFor("a"));
  registry.mount(repositoryRowsFor("a"));
  registry.mount(mutateRepositoryAtom);
  await settle();
  assert.equal(value(registry.get(workspaceRepositoriesFor("a")))?.length, 0);
  assert.equal(detailRequests, 1);
  assert.equal(auditRequests, 1);

  registry.set(mutateRepositoryAtom, {
    workspaceID: "a",
    repositoryID: 99,
    installationID: 42,
    connected: true,
  });
  await settle();
  assert.deepEqual(registry.get(repositoryRowsFor("a")).get(99), {
    connected: true,
    status: "pending",
  });
  connected = true;
  releaseConnect(Response.json(repositoryBody));
  await settle(8);
  assert.deepEqual(registry.get(repositoryRowsFor("a")).get(99), {
    connected: true,
    status: "saved",
  });
  assert.equal(value(registry.get(workspaceRepositoriesFor("a")))?.length, 1);
  assert.equal(detailRequests, 2);
  assert.equal(auditRequests, 2);
});

test("reconnect uses the installation that currently grants the repository", async (t) => {
  let posted: unknown = null;
  let accessible = true;
  mockFetch(t, (path, init) => {
    const found = signedIn(path);
    if (found) return found;
    if (path === "/api/workspaces/a") return Response.json(detailBody("a"));
    if (path === "/api/workspaces/a/audit-events?limit=20")
      return Response.json({ events: [], next_cursor: null });
    if (path === "/api/auth/github/installations")
      return Response.json([
        { id: 7, account: { login: "other" } },
        { id: 77, account: { login: "team" } },
      ]);
    if (path === "/api/auth/github/repositories?installation_id=7") return Response.json([]);
    if (path === "/api/auth/github/repositories?installation_id=77")
      return Response.json(
        accessible
          ? [
              {
                id: 99,
                installation_id: 77,
                full_name: "team/service",
                private: true,
                selected: false,
              },
            ]
          : [],
      );
    if (path === "/api/workspaces/a/repositories" && init?.method === "POST") {
      posted = JSON.parse(String(init.body));
      return Response.json({ ...repositoryBody, installation_id: 77 });
    }
    if (path === "/api/workspaces/a/repositories")
      return Response.json({ repositories: [repositoryBody] });
    throw new Error(`unexpected request ${path}`);
  });
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(workspaceRepositoriesFor("a"));
  registry.mount(repositoryRowsFor("a"));
  registry.mount(mutateRepositoryAtom);
  await settle();

  const reconnect = {
    workspaceID: "a",
    repositoryID: 99,
    installationID: 42,
    connected: true,
    reconnect: true,
  };
  registry.set(mutateRepositoryAtom, reconnect);
  await settle(12);
  assert.deepEqual(posted, { repository_id: 99, installation_id: 77 });
  assert.equal(registry.get(repositoryRowsFor("a")).get(99)?.status, "saved");

  posted = null;
  accessible = false;
  registry.set(mutateRepositoryAtom, reconnect);
  await settle(12);
  assert.equal(posted, null);
  assert.deepEqual(registry.get(repositoryRowsFor("a")).get(99), {
    connected: true,
    status: "failed",
    code: "repository_not_accessible",
  });
});

test("repository disconnect failure rolls back to the authoritative list state", async (t) => {
  let releaseDelete: (response: Response) => void = () => {};
  mockFetch(t, (path, init) => {
    const found = signedIn(path);
    if (found) return found;
    if (path === "/api/workspaces/a/repositories/99" && init?.method === "DELETE") {
      return new Promise<Response>((resolve) => {
        releaseDelete = resolve;
      });
    }
    if (path === "/api/workspaces/a/repositories")
      return Response.json({ repositories: [repositoryBody] });
    throw new Error(`unexpected request ${path}`);
  });
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(workspaceRepositoriesFor("a"));
  registry.mount(repositoryRowsFor("a"));
  registry.mount(mutateRepositoryAtom);
  await settle();
  registry.set(mutateRepositoryAtom, {
    workspaceID: "a",
    repositoryID: 99,
    installationID: 42,
    connected: false,
  });
  await settle();
  assert.equal(registry.get(repositoryRowsFor("a")).get(99)?.status, "pending");
  releaseDelete(Response.json({ error: "github_unavailable" }, { status: 502 }));
  await settle();
  assert.deepEqual(registry.get(repositoryRowsFor("a")).get(99), {
    connected: false,
    status: "failed",
    code: "github_unavailable",
  });
  assert.equal(value(registry.get(workspaceRepositoriesFor("a")))?.[0]?.status, "active");
});

test("concurrent repository mutations stay independent", async (t) => {
  const releases = new Map<number, (response: Response) => void>();
  const bodies = [repositoryBody, { ...repositoryBody, id: 100, full_name: "team/other" }];
  mockFetch(t, (path, init) => {
    const found = signedIn(path);
    if (found) return found;
    if (path === "/api/workspaces/a/repositories" && init?.method === "POST") {
      const body = JSON.parse(String(init.body)) as { repository_id: number };
      return new Promise<Response>((resolve) => releases.set(body.repository_id, resolve));
    }
    if (path === "/api/workspaces/a/repositories") return Response.json({ repositories: bodies });
    throw new Error(`unexpected request ${path}`);
  });
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(workspaceRepositoriesFor("a"));
  registry.mount(repositoryRowsFor("a"));
  registry.mount(mutateRepositoryAtom);
  await settle();
  registry.set(mutateRepositoryAtom, {
    workspaceID: "a",
    repositoryID: 99,
    installationID: 42,
    connected: true,
  });
  registry.set(mutateRepositoryAtom, {
    workspaceID: "a",
    repositoryID: 100,
    installationID: 42,
    connected: true,
  });
  await settle();
  assert.equal(registry.get(repositoryRowsFor("a")).get(99)?.status, "pending");
  assert.equal(registry.get(repositoryRowsFor("a")).get(100)?.status, "pending");
  releases.get(100)?.(Response.json(bodies[1]));
  await settle();
  assert.equal(registry.get(repositoryRowsFor("a")).get(100)?.status, "saved");
  assert.equal(registry.get(repositoryRowsFor("a")).get(99)?.status, "pending");
  releases.get(99)?.(Response.json(bodies[0]));
  await settle();
  assert.equal(registry.get(repositoryRowsFor("a")).get(99)?.status, "saved");
});

test("settings updates expose optimism through detail and list views without flashing back", async (t) => {
  const namedList = (name: string) => ({
    workspaces: [workspace("a", name)],
    active_workspace_id: "a",
  });
  let releasePatch: (response: Response) => void = () => {};
  let detailRequests = 0;
  let listRequests = 0;
  const detailReleases: Array<(response: Response) => void> = [];
  const listReleases: Array<(response: Response) => void> = [];
  mockFetch(t, (path, init) => {
    const found = signedIn(path);
    if (found) return found;
    if (path === "/api/workspaces/a" && init?.method === "PATCH") {
      return new Promise<Response>((resolve) => {
        releasePatch = resolve;
      });
    }
    if (path === "/api/workspaces/a") {
      detailRequests += 1;
      if (detailRequests === 1) return Response.json(detailBody("a", "Old name"));
      return new Promise<Response>((resolve) => detailReleases.push(resolve));
    }
    if (path === "/api/workspaces/a/audit-events?limit=20")
      return Response.json({ events: [], next_cursor: null });
    if (path === "/api/workspaces") {
      listRequests += 1;
      if (listRequests === 1) return Response.json(namedList("Old name"));
      return new Promise<Response>((resolve) => listReleases.push(resolve));
    }
    throw new Error(`unexpected request ${path}`);
  });
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(workspaceDetailViewFor("a"));
  registry.mount(workspaceListViewAtom);
  registry.mount(detailOverlayFor("a"));
  registry.mount(updateWorkspaceAtom("a"));
  await settle();
  assert.equal(value(registry.get(workspaceDetailViewFor("a")))?.name, "Old name");
  assert.equal(value(registry.get(workspaceListViewAtom))?.workspaces[0]?.name, "Old name");

  registry.set(updateWorkspaceAtom("a"), { name: "New name" });
  await settle();
  assert.deepEqual(registry.get(detailOverlayFor("a")), {
    values: { name: "New name" },
    status: "pending",
  });
  assert.equal(value(registry.get(workspaceDetailViewFor("a")))?.name, "New name");
  assert.equal(value(registry.get(workspaceListViewAtom))?.workspaces[0]?.name, "New name");

  releasePatch(Response.json(detailBody("a", "New name")));
  await settle(5);
  assert.equal(detailRequests, 2);
  assert.equal(listRequests, 1);
  assert.equal(registry.get(detailOverlayFor("a"))?.status, "pending");
  assert.equal(value(registry.get(workspaceDetailViewFor("a")))?.name, "New name");
  assert.equal(value(registry.get(workspaceListViewAtom))?.workspaces[0]?.name, "New name");

  detailReleases[0]?.(Response.json(detailBody("a", "New name")));
  await settle(5);
  assert.equal(listRequests, 2);
  assert.equal(registry.get(detailOverlayFor("a"))?.status, "pending");

  listReleases[0]?.(Response.json(namedList("New name")));
  await settle(8);
  assert.equal(registry.get(detailOverlayFor("a")), null);
  assert.equal(value(registry.get(workspaceDetailViewFor("a")))?.name, "New name");
  assert.equal(value(registry.get(workspaceListViewAtom))?.workspaces[0]?.name, "New name");
});

test("failed settings updates drop the overlay and expose one family-scoped error", async (t) => {
  let releasePatch: (response: Response) => void = () => {};
  mockFetch(t, (path, init) => {
    const found = signedIn(path);
    if (found) return found;
    if (path === "/api/workspaces/a" && init?.method === "PATCH") {
      return new Promise<Response>((resolve) => {
        releasePatch = resolve;
      });
    }
    if (path === "/api/workspaces/a") return Response.json(detailBody("a", "Old name"));
    throw new Error(`unexpected request ${path}`);
  });
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(workspaceDetailFor("a"));
  registry.mount(detailOverlayFor("a"));
  registry.mount(updateWorkspaceAtom("a"));
  await settle();
  registry.set(updateWorkspaceAtom("a"), { name: "New name" });
  await settle();
  assert.equal(registry.get(detailOverlayFor("a"))?.status, "pending");
  releasePatch(Response.json({ error: "invalid_name" }, { status: 400 }));
  await settle();
  assert.equal(registry.get(detailOverlayFor("a")), null);
  assert.equal(registry.get(updateWorkspaceAtom("a"))._tag, "Failure");
  assert.equal(registry.get(updateWorkspaceAtom("b"))._tag, "Initial");
  assert.equal(value(registry.get(workspaceDetailFor("a")))?.name, "Old name");
});

test("insufficient_role refreshes the workspace list and detail", async (t) => {
  let listRequests = 0;
  let detailRequests = 0;
  mockFetch(t, (path, init) => {
    const found = signedIn(path);
    if (found) return found;
    if (path === "/api/workspaces") {
      listRequests++;
      return Response.json(listBody("a"));
    }
    if (path === "/api/workspaces/a" && init?.method === "PATCH") {
      return Response.json({ error: "insufficient_role" }, { status: 403 });
    }
    if (path === "/api/workspaces/a") {
      detailRequests++;
      return Response.json(detailBody("a"));
    }
    throw new Error(`unexpected request ${path}`);
  });
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(workspacesAtom);
  registry.mount(workspaceDetailFor("a"));
  registry.mount(updateWorkspaceAtom("a"));
  await settle();
  assert.equal(listRequests, 1);
  assert.equal(detailRequests, 1);
  registry.set(updateWorkspaceAtom("a"), { description: "not allowed" });
  await settle(8);
  assert.equal(listRequests, 2);
  assert.equal(detailRequests, 2);
});

test("permissions mirror the server matrix", () => {
  for (const action of ["view", "activeWorkspace"] as const)
    assert.equal(can("member", action), true, action);
  for (const action of [
    "updateSettings",
    "manageRepositories",
    "addMember",
    "removeMember",
    "fullAudit",
  ] as const) {
    assert.equal(can("member", action), false, action);
    assert.equal(can("admin", action), true, action);
  }
  for (const action of [
    "addAdmin",
    "removeAdmin",
    "changeRoles",
    "transferOwnership",
    "deleteWorkspace",
  ] as const) {
    assert.equal(can("admin", action), false, action);
    assert.equal(can("owner", action), true, action);
  }
  assert.equal(can("missing", "view"), false);
  assert.equal(can(undefined, "view"), false);
});

test("detail failure and empty member/repository states are exposed distinctly", async (t) => {
  mockFetch(t, (path) => {
    const found = signedIn(path);
    if (found) return found;
    if (path === "/api/workspaces/a")
      return Response.json({ error: "database_unavailable" }, { status: 503 });
    if (path === "/api/workspaces/a/members?limit=100")
      return Response.json({ members: [], next_cursor: null });
    if (path === "/api/workspaces/a/repositories") return Response.json({ repositories: [] });
    throw new Error(`unexpected request ${path}`);
  });
  const registry = AtomRegistry.make();
  t.after(() => registry.dispose());
  registry.mount(workspaceDetailFor("a"));
  registry.mount(workspaceMembersFor("a"));
  registry.mount(workspaceRepositoriesFor("a"));
  await settle();
  assert.equal(registry.get(workspaceDetailFor("a"))._tag, "Failure");
  assert.deepEqual(value(registry.get(workspaceMembersFor("a"))), []);
  assert.deepEqual(value(registry.get(workspaceRepositoriesFor("a"))), []);
});

test("disposing the registry aborts an in-flight workspace request", async (t) => {
  let signal: AbortSignal | null | undefined;
  mockFetch(t, (path, init) => {
    const found = signedIn(path);
    if (found) return found;
    if (path === "/api/workspaces/a") {
      signal = init?.signal;
      return new Promise<Response>(() => {});
    }
    throw new Error(`unexpected request ${path}`);
  });
  const registry = AtomRegistry.make();
  registry.mount(workspaceDetailFor("a"));
  await settle();
  assert.equal(signal?.aborted, false);
  registry.dispose();
  assert.equal(signal?.aborted, true);
});

test("interrupting a members paging loop aborts the in-flight fetch", async (t) => {
  let signal: AbortSignal | null | undefined;
  mockFetch(t, (path, init) => {
    const found = signedIn(path);
    if (found) return found;
    if (path === "/api/workspaces/a/members?limit=100") {
      signal = init?.signal;
      return new Promise<Response>(() => {});
    }
    throw new Error(`unexpected request ${path}`);
  });
  const registry = AtomRegistry.make();
  registry.mount(workspaceMembersFor("a"));
  await settle();
  assert.equal(signal?.aborted, false);
  registry.dispose();
  assert.equal(signal?.aborted, true);
});

test("workspace detail schema rejects missing owner metadata", async () => {
  await assert.rejects(
    Effect.runPromise(decode(WorkspaceDetail, { ...detailBody("a"), owner: null })),
  );
});
