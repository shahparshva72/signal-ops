import { useEffect, useState } from "react";
import { useAtomRefresh, useAtomSet, useAtomValue } from "@effect/atom-react";
import { Effect, Schema } from "effect";
import { Atom } from "effect/reactivity";
import { requestJson } from "./api.ts";
import { whenSignedIn, withSession } from "./auth-atoms.ts";
import { resultProblem } from "./auth-messages.ts";
import { mutateJson } from "./workspace-api.ts";
import { ProblemNote, muted } from "./ui.tsx";
import { Button } from "./components/ui/button.tsx";
import { orderedSections } from "./analysis-sections.ts";

const Analysis = Schema.Struct({
  status: Schema.Literals(["idle", "queued", "running", "completed", "failed"]),
  commit_sha: Schema.NullOr(Schema.String),
  failure: Schema.NullOr(Schema.String),
  memory_sha: Schema.NullOr(Schema.String),
  memory: Schema.NullOr(Schema.Record(Schema.String, Schema.String)),
});
const Accepted = Schema.Struct({ id: Schema.String, commit_sha: Schema.String });

const analysisFor = Atom.family((path: string) =>
  Atom.make((get) =>
    whenSignedIn<typeof Analysis.Type | null>(get, requestJson(Analysis, path), null),
  ),
);
const startFor = Atom.family((path: string) =>
  Atom.fn<void>()((_, { registry }) =>
    withSession(registry, (csrf) => mutateJson(Accepted, path, "POST", csrf)).pipe(
      Effect.tap(() => Effect.sync(() => registry.refresh(analysisFor(path)))),
    ),
  ),
);

type Props = { workspaceID: string; repositoryID: number; manager: boolean };

export function RepositoryAnalysis({ workspaceID, repositoryID, manager }: Props) {
  const [open, setOpen] = useState(false);
  const path = `/api/workspaces/${encodeURIComponent(workspaceID)}/repositories/${repositoryID}/analysis`;
  return (
    <div className="mt-2">
      <Button
        type="button"
        variant="outline"
        size="sm"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        {open ? "Hide analysis" : "Repository intelligence"}
      </Button>
      {open ? <AnalysisPanel key={path} path={path} manager={manager} /> : null}
    </div>
  );
}

function AnalysisPanel({ path, manager }: { path: string; manager: boolean }) {
  const result = useAtomValue(analysisFor(path));
  const refresh = useAtomRefresh(analysisFor(path));
  const start = useAtomSet(startFor(path));
  const submission = useAtomValue(startFor(path));
  const data = result._tag === "Success" ? result.value : null;
  const busy = data?.status === "queued" || data?.status === "running";
  useEffect(() => {
    if (!busy || result.waiting) return;
    const timer = window.setTimeout(refresh, 10000);
    return () => window.clearTimeout(timer);
  }, [busy, refresh, result]);

  const loadError = resultProblem(result);
  const submitError = resultProblem(submission);
  if (!data) {
    return (
      <div className="mt-2">
        {loadError ? <ProblemNote problem={loadError} /> : null}
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={result.waiting}
          onClick={() => refresh()}
        >
          {result.waiting ? "Loading…" : "Retry"}
        </Button>
      </div>
    );
  }

  return (
    <div className="mt-3 max-w-2xl space-y-3 text-sm">
      <p role="status" className={muted}>
        {data.status === "idle" ? "No analysis yet" : data.status} {data.commit_sha?.slice(0, 8)}
        {data.failure ? ` · ${data.failure.replaceAll("_", " ")}` : ""}
      </p>
      {manager ? (
        <>
          <p className={muted}>Sends a snapshot to Fly Sprites and selected excerpts to Claude.</p>
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={busy || submission.waiting || result.waiting}
            onClick={() => start(undefined)}
          >
            {busy || submission.waiting ? "Analyzing…" : "Analyze repository"}
          </Button>
          {submitError ? <ProblemNote problem={submitError} /> : null}
        </>
      ) : null}
      {data.memory ? (
        <>
          <h4 className="font-medium">Saved analysis · {data.memory_sha?.slice(0, 8)}</h4>
          <dl className="space-y-3">
            {orderedSections(data.memory).map(([key, value]) => (
              <div key={key}>
                <dt className="font-medium capitalize">{key}</dt>
                <dd className="break-words whitespace-pre-wrap">{value}</dd>
              </div>
            ))}
          </dl>
        </>
      ) : null}
    </div>
  );
}
