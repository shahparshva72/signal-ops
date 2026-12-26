import { Effect, Schema } from "effect";
import { request, requestJson } from "./api.ts";

export { ApiError } from "./api.ts";

const User = Schema.Struct({
  id: Schema.String,
  name: Schema.String,
  login: Schema.String,
  github_id: Schema.Number,
});
export const Session = Schema.Struct({ user: User, csrf_token: Schema.String });
export const AuthConfig = Schema.Struct({ enabled: Schema.Boolean });
export const Installations = Schema.Array(
  Schema.Struct({
    id: Schema.Number,
    account: Schema.Struct({ login: Schema.String }),
  }),
);
export const Repositories = Schema.Array(
  Schema.Struct({
    id: Schema.Number,
    installation_id: Schema.Number,
    full_name: Schema.String,
    private: Schema.Boolean,
    selected: Schema.Boolean,
  }),
);
export const Sessions = Schema.Array(
  Schema.Struct({
    id: Schema.String,
    created_at: Schema.String,
    last_seen_at: Schema.String,
    expires_at: Schema.String,
    current: Schema.Boolean,
  }),
);

export type Session = typeof Session.Type;
export type Repository = (typeof Repositories.Type)[number];

/** Resolves to `null` for an anonymous visitor; every other failure stays a failure. */
export const fetchSession = requestJson(Session, "/api/auth/me").pipe(
  Effect.catchIf(
    (error) => error.status === 401,
    () => Effect.succeed(null),
  ),
);

export const fetchAuthConfig = requestJson(AuthConfig, "/api/auth/config");
export const fetchInstallations = requestJson(Installations, "/api/auth/github/installations");
export const fetchSessions = requestJson(Sessions, "/api/auth/sessions");
export const fetchRepositories = (installationID: number) =>
  requestJson(Repositories, `/api/auth/github/repositories?installation_id=${installationID}`);

export const mutate = (path: string, method: string, csrf: string, body?: unknown) =>
  request(path, {
    method,
    headers: { "X-CSRF-Token": csrf, "Content-Type": "application/json" },
    ...(body === undefined ? {} : { body: JSON.stringify(body) }),
  }).pipe(Effect.asVoid);
