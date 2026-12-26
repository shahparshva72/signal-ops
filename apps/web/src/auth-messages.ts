import { Option } from "effect";
import { AsyncResult } from "effect/reactivity";
import type { ApiError } from "./auth-api.ts";

export type Problem = { readonly message: string; readonly reauthorize: boolean };

const problems: Record<string, Problem> = {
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
