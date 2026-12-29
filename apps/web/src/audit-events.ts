import { Predicate } from "effect";
import type { AuditEvent } from "./workspace-api.ts";

const text = (value: unknown) => (typeof value === "string" ? value : "something");
const object = (value: unknown) => (Predicate.isObject(value) ? value : undefined);

const revokedSentence = (fullName: string, reason: string) => {
  switch (reason) {
    case "installation_deleted":
      return `Access to ${fullName} was removed when its GitHub installation was deleted`;
    case "installation_suspended":
      return `Access to ${fullName} was suspended on GitHub`;
    case "repository_removed":
      return `Access to ${fullName} was removed from its GitHub installation`;
    case "repository_deleted":
      return `${fullName} was deleted on GitHub`;
    case "repository_transferred":
      return `${fullName} was transferred on GitHub`;
    default:
      return `GitHub access to ${fullName} changed`;
  }
};

export const describeAuditEvent = (event: AuditEvent) => {
  const actor = event.actor?.name ?? "GitHub";
  const metadata = event.metadata;
  switch (event.event_type) {
    case "mcp_policy_updated":
      return `${actor} updated the deployment MCP policy`;
    case "mcp_discover":
      return `${actor} requested MCP tool discovery`;
    case "mcp_run":
      return `${actor} queued an MCP run`;
    case "mcp_pause":
      return `${actor} paused scheduled MCP runs`;
    case "mcp_frequency":
    case "mcp_save":
      return `${actor} updated MCP monitoring`;
    case "mcp_evidence":
      return `${actor} requested read-only MCP evidence`;
    case "mcp_completed":
      return "MCP execution completed";
    case "source_added":
      return `${actor} connected a ${text(metadata.kind)} source`;
    case "source_removed":
      return `${actor} removed a ${text(metadata.kind)} source`;
    case "issue_requested":
      return actor + " requested issue publication";
    case "issue_published":
      return actor + " published an issue";
    case "issue_released":
      return actor + " cleared an unconfirmed issue request";
    case "issue_rejected":
      return actor + " received a rejection from the tracker";
    case "incident_defaults":
      return actor + " changed incident source defaults";
    case "incident_settings":
      return actor + " changed correlation settings";
    case "incident_merge":
      return actor + " merged incidents";
    case "incident_split":
      return actor + " split a signal into a new incident";
    case "incident_status":
      return actor + " marked an incident " + text(metadata.status);
    case "investigation_settings_updated":
      return actor + " updated investigation settings";
    case "investigation_queued":
      return actor + " queued an AI investigation";
    case "investigation_step":
      return `${actor} advanced an investigation`;
    case "investigation_completed":
      return actor + " completed an AI investigation";
    case "signal_investigated":
      return `${actor} started a signal investigation`;
    case "repository_analysis_requested":
      return `${actor} requested analysis of commit ${text(metadata.commit_sha).slice(0, 8)}`;
    case "repository_analysis_completed":
      return `Analysis completed for commit ${text(metadata.commit_sha).slice(0, 8)}`;
    case "workspace_created":
      return `${actor} created this workspace`;
    case "workspace_updated":
      return `${actor} updated workspace settings`;
    case "member_added":
      return `${actor} added ${text(metadata.login)}`;
    case "member_removed":
      return `${actor} removed ${text(metadata.login)}`;
    case "member_left":
      return `${actor} left the workspace`;
    case "member_role_changed":
      return `${actor} changed ${text(metadata.login)} from ${text(metadata.from)} to ${text(metadata.to)}`;
    case "ownership_transferred":
      return `${actor} transferred ownership to ${text(metadata.to_login)}`;
    case "repository_connected":
      return `${actor} connected ${text(metadata.full_name)}`;
    case "repository_disconnected":
      return `${actor} disconnected ${text(metadata.full_name)}`;
    case "repository_access_revoked":
      return revokedSentence(text(metadata.full_name), text(metadata.reason));
    case "repository_updated": {
      const from = object(metadata.from);
      const to = object(metadata.to);
      const fromName = text(from?.full_name);
      const toName = text(to?.full_name);
      if (fromName !== toName) return `GitHub renamed ${fromName} to ${toName}`;
      if (from?.private !== to?.private && typeof to?.private === "boolean") {
        return `${toName} is now ${to.private ? "private" : "public"} on GitHub`;
      }
      return `GitHub changed the default branch of ${toName} to ${text(to?.default_branch)}`;
    }
    default:
      return `${actor} recorded ${event.event_type.replaceAll("_", " ")}`;
  }
};
