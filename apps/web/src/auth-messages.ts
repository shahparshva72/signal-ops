import { Option } from "effect";
import { AsyncResult } from "effect/reactivity";
import type { ApiError } from "./auth-api.ts";

export type Problem = { readonly message: string; readonly reauthorize: boolean };

const problems: Record<string, Problem> = {
  issue_invalid: {
    message:
      "Approve the draft and check the title, body and destination. The body limit is 12,000 UTF-8 bytes.",
    reauthorize: false,
  },
  issue_missing: {
    message: "The investigation is unavailable or moved. Refresh history.",
    reauthorize: false,
  },
  issue_reserved: {
    message:
      "This destination already has a publication or a pending request. Check the tracker before retrying.",
    reauthorize: false,
  },
  issue_uncertain: {
    message:
      "Publication could not be confirmed. Check the tracker. Repeat submissions are blocked to avoid duplicates.",
    reauthorize: false,
  },
  issue_not_pending: {
    message:
      "Nothing to clear. A request from the last two minutes may still be in progress, and published issues stay.",
    reauthorize: false,
  },
  issue_rejected: {
    message: "The tracker rejected the request. Verify permissions, credentials and destination.",
    reauthorize: false,
  },
  incident_scope: {
    message:
      "This merge crosses a repository or environment boundary. Review correlation settings.",
    reauthorize: false,
  },
  incident_missing: {
    message: "The incident changed or is unavailable. Refresh incidents.",
    reauthorize: false,
  },
  mcp_disabled: {
    message:
      "Managed runs are disabled. The operator must configure Sprites before scheduling or running tools.",
    reauthorize: false,
  },
  mcp_daily_limit: {
    message:
      "Daily MCP budget reached. Check the workspace and deployment limits or retry after midnight UTC.",
    reauthorize: false,
  },
  mcp_source_limit: {
    message: "This workspace has reached its MCP source limit.",
    reauthorize: false,
  },
  mcp_host_denied: {
    message:
      "This hostname is not approved. Check the server URL and outbound hosts with the deployment operator.",
    reauthorize: false,
  },
  mcp_package_denied: {
    message: "The deployment operator must approve this exact package and version.",
    reauthorize: false,
  },
  invalid_mcp_policy: {
    message:
      "Use exact public hostnames, pinned package versions and positive limits within the displayed ranges.",
    reauthorize: false,
  },
  mcp_busy: {
    message: "A run is already active. Refresh runs to see its status.",
    reauthorize: false,
  },
  mcp_config: {
    message:
      "Check the HTTPS address or pinned package, approved tool and field mapping. Managed connections require Sprites on the server.",
    reauthorize: false,
  },
  sentry_unavailable: {
    message:
      "Could not list projects. Check the organization and Sentry read token, or enter a project ID manually.",
    reauthorize: false,
  },
  invalid_exa_settings: {
    message:
      "Exa search needs both the gateway URL from Fly's connector page and a search query of up to 240 characters, or neither. The URL looks like http://sprite.internal/v1/gateway/exa/<connection id>.",
    reauthorize: false,
  },
  invalid_memory_settings: {
    message: "Check your Fly Pinecone gateway URL or supply a valid key for direct mode.",
    reauthorize: false,
  },
  invalid_investigation_settings: {
    message: "Check limits and keep each text field within 4,000 UTF-8 bytes.",
    reauthorize: false,
  },
  investigation_disabled: {
    message: "Enable AI investigation for this repository first.",
    reauthorize: false,
  },
  investigation_busy: {
    message: "Another manager is investigating this signal.",
    reauthorize: false,
  },
  investigation_budget: {
    message: "Daily investigation limit reached. Retry after midnight UTC.",
    reauthorize: false,
  },
  analysis_required: {
    message: "Analyze the mapped repository in Repositories first.",
    reauthorize: false,
  },
  source_exists: {
    message: "This project is already connected for that provider.",
    reauthorize: false,
  },
  invalid_source: {
    message: "Check the project, repository and secret (24–512 characters).",
    reauthorize: false,
  },
  analysis_disabled: {
    message: "Configure Sprites and Claude on the API server to enable analysis.",
    reauthorize: false,
  },
  rate_limited: {
    message: "Too many requests. Wait a moment, then try again.",
    reauthorize: false,
  },
  network_unavailable: {
    message: "SignalOps could not be reached. Check your connection, then try again.",
    reauthorize: false,
  },
  github_unavailable: {
    message: "GitHub is not responding. Try again shortly.",
    reauthorize: false,
  },
  github_reauthorization_required: {
    message: "GitHub needs you to authorize SignalOps again.",
    reauthorize: true,
  },
  github_access_denied: {
    message:
      "GitHub denied access. The installation may be suspended or your access may have changed.",
    reauthorize: false,
  },
  repository_not_accessible: {
    message: "GitHub no longer grants access to this repository. Refresh connections.",
    reauthorize: false,
  },
  unauthorized: { message: "Your session has ended.", reauthorize: true },
  csrf_failed: { message: "Your session could not be verified.", reauthorize: true },
  last_owner: {
    message: "The last owner cannot leave, be removed, or be demoted. Transfer ownership first.",
    reauthorize: false,
  },
  already_member: { message: "That person is already a workspace member.", reauthorize: false },
  user_not_found: {
    message: "No active SignalOps account was found for that GitHub username.",
    reauthorize: false,
  },
  insufficient_role: {
    message:
      "Your workspace role does not allow that action. The workspace may have changed; refresh and try again.",
    reauthorize: false,
  },
  workspace_not_found: {
    message: "That workspace is unavailable or you are no longer a member.",
    reauthorize: false,
  },
  confirmation_mismatch: {
    message: "The confirmation does not match. Check the workspace slug and try again.",
    reauthorize: false,
  },
  invalid_name: {
    message: "Use a workspace name between 1 and 80 characters.",
    reauthorize: false,
  },
  invalid_description: {
    message: "Use a description of at most 500 characters without control characters.",
    reauthorize: false,
  },
  invalid_request: { message: "The request was incomplete or malformed.", reauthorize: false },
  invalid_role: { message: "Choose a valid workspace role.", reauthorize: false },
  invalid_username: { message: "Enter a valid GitHub username.", reauthorize: false },
  invalid_pagination: { message: "That page of results is not available.", reauthorize: false },
  slug_unavailable: {
    message: "A workspace address could not be allocated for that name. Try a different name.",
    reauthorize: false,
  },
  database_unavailable: {
    message: "SignalOps storage is unavailable. Try again shortly.",
    reauthorize: false,
  },
  member_not_found: {
    message: "That person is not a member of this workspace.",
    reauthorize: false,
  },
  repository_not_found: {
    message: "That repository is not connected to this workspace.",
    reauthorize: false,
  },
};

const fallback: Problem = {
  message: "That could not be completed. Try again.",
  reauthorize: false,
};

/** Maps an API error code to user-facing copy and whether signing in again helps. */
export const describeProblem = (code: string | undefined): Problem =>
  (code === undefined ? undefined : problems[code]) ?? fallback;

/** The problem behind a failed result, or `null` when it has not failed. */
export const resultProblem = <A>(result: AsyncResult.AsyncResult<A, ApiError>): Problem | null =>
  result._tag === "Failure"
    ? describeProblem(Option.getOrUndefined(AsyncResult.error(result))?.code)
    : null;
