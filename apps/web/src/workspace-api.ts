import { Schema } from "effect";
import { requestJson } from "./api.ts";
import { mutate } from "./auth-api.ts";

export const WorkspaceRoleSchema = Schema.Literals(["member", "admin", "owner"]);
export type WorkspaceRole = typeof WorkspaceRoleSchema.Type;

export const WorkspaceSchema = Schema.Struct({
  id: Schema.String,
  name: Schema.String,
  slug: Schema.String,
  description: Schema.String,
  role: WorkspaceRoleSchema,
  created_at: Schema.String,
  updated_at: Schema.String,
});
export const WorkspaceList = Schema.Struct({
  workspaces: Schema.Array(WorkspaceSchema),
  active_workspace_id: Schema.NullOr(Schema.String),
});

const Owner = Schema.Struct({ id: Schema.String, name: Schema.String, login: Schema.String });
export const WorkspaceDetail = Schema.Struct({
  id: Schema.String,
  name: Schema.String,
  slug: Schema.String,
  description: Schema.String,
  role: WorkspaceRoleSchema,
  created_at: Schema.String,
  updated_at: Schema.String,
  member_count: Schema.Number,
  repository_count: Schema.Number,
  owner: Owner,
});

export const Member = Schema.Struct({
  user_id: Schema.String,
  name: Schema.String,
  login: Schema.String,
  role: Schema.Literals(["member", "admin", "owner"]),
  active: Schema.Boolean,
  joined_at: Schema.String,
});
export const MembersPage = Schema.Struct({
  members: Schema.Array(Member),
  next_cursor: Schema.NullOr(Schema.String),
});

export const RepositoryStatusSchema = Schema.Literals(["active", "inaccessible", "disconnected"]);
export type RepositoryStatus = typeof RepositoryStatusSchema.Type;
export const WorkspaceRepository = Schema.Struct({
  id: Schema.Number,
  installation_id: Schema.Number,
  full_name: Schema.String,
  private: Schema.Boolean,
  default_branch: Schema.NullOr(Schema.String),
  status: RepositoryStatusSchema,
  created_at: Schema.String,
  updated_at: Schema.String,
});
export const WorkspaceRepositories = Schema.Struct({
  repositories: Schema.Array(WorkspaceRepository),
});

export const AuditEvent = Schema.Struct({
  id: Schema.Number,
  event_type: Schema.String,
  actor: Schema.NullOr(Schema.Struct({ name: Schema.String, login: Schema.String })),
  metadata: Schema.Record(Schema.String, Schema.Unknown),
  created_at: Schema.String,
});
export const AuditPage = Schema.Struct({
  events: Schema.Array(AuditEvent),
  next_cursor: Schema.NullOr(Schema.String),
});

export type Workspace = (typeof WorkspaceList.Type.workspaces)[number];
export type WorkspaceList = typeof WorkspaceList.Type;
export type WorkspaceDetail = typeof WorkspaceDetail.Type;
export type Member = typeof Member.Type;
export type WorkspaceRepository = typeof WorkspaceRepository.Type;
export type MembersPage = typeof MembersPage.Type;
export type AuditEvent = typeof AuditEvent.Type;
export type AuditPage = typeof AuditPage.Type;

const workspacePath = (workspaceID: string, suffix = "") =>
  `/api/workspaces/${encodeURIComponent(workspaceID)}${suffix}`;

export const fetchWorkspaces = requestJson(WorkspaceList, "/api/workspaces");
export const fetchWorkspaceDetail = (workspaceID: string) =>
  requestJson(WorkspaceDetail, workspacePath(workspaceID));
export const fetchWorkspaceRepositories = (workspaceID: string) =>
  requestJson(WorkspaceRepositories, workspacePath(workspaceID, "/repositories"));

export const fetchMembersPage = (workspaceID: string, cursor: string | null = null) =>
  requestJson(
    MembersPage,
    workspacePath(
      workspaceID,
      `/members?limit=100${cursor === null ? "" : `&cursor=${encodeURIComponent(cursor)}`}`,
    ),
  );

export const fetchAuditPage = (workspaceID: string, cursor: string | null = null) =>
  requestJson(
    AuditPage,
    workspacePath(
      workspaceID,
      `/audit-events?limit=20${cursor === null ? "" : `&cursor=${encodeURIComponent(cursor)}`}`,
    ),
  );

export const mutateJson = <A>(
  schema: Schema.Decoder<A>,
  path: string,
  method: string,
  csrf: string,
  body?: unknown,
) =>
  requestJson(schema, path, {
    method,
    headers: { "X-CSRF-Token": csrf, "Content-Type": "application/json" },
    ...(body === undefined ? {} : { body: JSON.stringify(body) }),
  });

export const mutateWorkspace = (
  workspaceID: string,
  method: string,
  csrf: string,
  suffix = "",
  body?: unknown,
) => mutate(workspacePath(workspaceID, suffix), method, csrf, body);

export const mutateWorkspaceJson = <A>(
  schema: Schema.Decoder<A>,
  workspaceID: string,
  method: string,
  csrf: string,
  suffix = "",
  body?: unknown,
) => mutateJson(schema, workspacePath(workspaceID, suffix), method, csrf, body);
