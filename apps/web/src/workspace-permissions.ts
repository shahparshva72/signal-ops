import type { WorkspaceRole } from "./workspace-api.ts";

export type WorkspaceAction =
  | "view"
  | "activeWorkspace"
  | "updateSettings"
  | "manageRepositories"
  | "addMember"
  | "addAdmin"
  | "removeMember"
  | "removeAdmin"
  | "changeRoles"
  | "transferOwnership"
  | "deleteWorkspace"
  | "fullAudit";

const permissions: Record<WorkspaceRole, ReadonlySet<WorkspaceAction>> = {
  member: new Set(["view", "activeWorkspace"]),
  admin: new Set([
    "view",
    "activeWorkspace",
    "updateSettings",
    "manageRepositories",
    "addMember",
    "removeMember",
    "fullAudit",
  ]),
  owner: new Set([
    "view",
    "activeWorkspace",
    "updateSettings",
    "manageRepositories",
    "addMember",
    "addAdmin",
    "removeMember",
    "removeAdmin",
    "changeRoles",
    "transferOwnership",
    "deleteWorkspace",
    "fullAudit",
  ]),
};

export const can = (role: WorkspaceRole | string | undefined, action: WorkspaceAction) =>
  role === "member" || role === "admin" || role === "owner" ? permissions[role].has(action) : false;
