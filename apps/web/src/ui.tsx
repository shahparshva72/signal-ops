import type { ReactNode } from "react";
import { Option } from "effect";
import { AsyncResult } from "effect/reactivity";
import { AlertCircle, Inbox } from "lucide-react";
import type { Problem } from "./auth-messages.ts";
import { Alert, AlertDescription } from "./components/ui/alert.tsx";
import { Badge as StatusBadge } from "./components/ui/badge.tsx";
import { Skeleton } from "./components/ui/skeleton.tsx";

export const signInPath = "/api/auth/github/start";
export const muted = "text-muted-foreground";
export const fieldLabel = "grid gap-2 text-xs font-medium";
export const checkboxLabel = "flex items-start gap-2 text-xs font-medium leading-relaxed";
export const formHint = "text-xs leading-relaxed text-muted-foreground";
export function ProblemNote({ problem, className = "" }: { problem: Problem; className?: string }) {
  return (
    <Alert variant="destructive" className={`border-destructive/25 ${className}`}>
      <AlertCircle aria-hidden="true" />
      <AlertDescription>
        {problem.message}
        {problem.reauthorize ? (
          <>
            {" "}
            <a href={signInPath}>Sign in again</a>
          </>
        ) : null}
      </AlertDescription>
    </Alert>
  );
}

export const formatTime = (iso: string) =>
  new Date(iso).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });

export const severityTone = (severity: string) => {
  const value = severity.toLowerCase();
  if (value === "critical" || value === "fatal" || value === "error") return "danger" as const;
  if (value === "warning" || value === "warn") return "warning" as const;
  if (value === "ok" || value === "resolved" || value === "info") return "good" as const;
  return "neutral" as const;
};

export const incidentStatusTone = (status: string) => {
  if (status === "open") return "danger" as const;
  if (status === "investigating") return "warning" as const;
  if (status === "resolved") return "good" as const;
  return "neutral" as const;
};

const tones = {
  neutral: "border-border bg-muted/50 text-muted-foreground",
  warning: "border-warning/25 bg-warning/5 text-warning",
  danger: "border-destructive/25 bg-destructive/5 text-destructive",
  good: "border-good/25 bg-good/5 text-good",
};

export function Badge({
  children,
  tone = "neutral",
}: {
  children: ReactNode;
  tone?: keyof typeof tones;
}) {
  return (
    <StatusBadge variant="outline" className={tones[tone]}>
      {children}
    </StatusBadge>
  );
}

export function PageHeader({
  eyebrow,
  title,
  titleID,
  description,
  actions,
}: {
  eyebrow: string;
  title: string;
  titleID?: string;
  description?: ReactNode;
  actions?: ReactNode;
}) {
  return (
    <div className="flex flex-wrap items-start justify-between gap-4">
      <div className="min-w-0">
        <p className="eyebrow mb-3">{eyebrow}</p>
        <h1 id={titleID} className="text-3xl font-semibold tracking-tight break-words sm:text-4xl">
          {title}
        </h1>
        {description ? (
          <div className="mt-3 max-w-2xl text-sm leading-relaxed text-muted-foreground">
            {description}
          </div>
        ) : null}
      </div>
      {actions ? <div className="flex flex-wrap items-center gap-2">{actions}</div> : null}
    </div>
  );
}

export function LoadingState({ label = "Loading…" }: { label?: string }) {
  return (
    <div role="status" className="grid gap-4 py-5">
      <span className="sr-only">{label}</span>
      <Skeleton className="h-5 w-40" />
      <Skeleton className="h-24 w-full" />
      <Skeleton className="h-24 w-full" />
    </div>
  );
}

export function EmptyState({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className="grid justify-items-center gap-3 rounded-lg border border-dashed px-6 py-12 text-center">
      <span className="mb-1 grid size-10 place-items-center rounded-xl border bg-muted/60">
        <Inbox className="size-5 text-muted-foreground" aria-hidden="true" />
      </span>
      <h3 className="text-sm font-medium">{title}</h3>
      <div className="max-w-sm text-sm leading-relaxed text-muted-foreground">{children}</div>
    </div>
  );
}

export const resultValue = <A, E>(result: AsyncResult.AsyncResult<A, E>): A | undefined =>
  Option.getOrUndefined(AsyncResult.value(result));
