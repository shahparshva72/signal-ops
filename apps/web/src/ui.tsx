import type { ReactNode } from "react";
import { Option } from "effect";
import { AsyncResult } from "effect/reactivity";
import type { Problem } from "./auth-messages.ts";

export const signInPath = "/api/auth/github/start";

export const muted = "text-emerald-950/70";
export const field =
  "rounded border border-emerald-950/30 bg-transparent px-3 py-2 text-emerald-950 placeholder:text-emerald-950/70";

export function ProblemNote({ problem, className = "" }: { problem: Problem; className?: string }) {
  return (
    <p role="alert" className={`problem ${className}`}>
      {problem.message}
      {problem.reauthorize ? (
        <>
          {" "}
          <a className="underline" href={signInPath}>
            Sign in again
          </a>
        </>
      ) : null}
    </p>
  );
}

export const formatTime = (iso: string) =>
  new Date(iso).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });

export function Badge({
  children,
  tone = "neutral",
}: {
  children: ReactNode;
  tone?: "neutral" | "warning" | "danger" | "good";
}) {
  return <span className={`badge badge-${tone}`}>{children}</span>;
}

export const resultValue = <A, E>(result: AsyncResult.AsyncResult<A, E>): A | undefined =>
  Option.getOrUndefined(AsyncResult.value(result));
