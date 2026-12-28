import { useState } from "react";
import { useAtomRefresh, useAtomSet, useAtomValue } from "@effect/atom-react";
import { incidentBoardFor, editIncidentFor } from "./atoms.ts";
import { incidentScope, policyInput, statuses, type Board } from "./incidents.ts";
import { resultProblem } from "./auth-messages.ts";
import { workspaceDetailFor } from "./workspace-atoms.ts";
import { can } from "./workspace-permissions.ts";
import { InvestigationPanel } from "./investigation-panel.tsx";
import { ProblemNote, field, muted, formatTime } from "./ui.tsx";

function Settings({
  policy,
  save,
  busy,
}: {
  policy: Board["policy"];
  save: (p: Board["policy"]) => void;
  busy: boolean;
}) {
  return (
    <details className="rounded-lg border border-emerald-950/20 p-4">
      <summary className="cursor-pointer font-medium">Correlation settings</summary>
      <form
        className="grid gap-3 pt-4"
        key={JSON.stringify(policy)}
        onSubmit={(e) => {
          e.preventDefault();
          save(policyInput(new FormData(e.currentTarget)));
        }}
      >
        <p className={muted}>
          New signal groups use these workspace rules. Existing assignments stay in place. Matching
          trace IDs score 100, identical titles 75, service 35, endpoint and error type 40 each,
          release 10 and a shared attribute 15.
        </p>
        <div className="flex flex-wrap gap-4">
          <label className="grid gap-1">
            Time window (minutes)
            <input
              className={field}
              name="minutes"
              type="number"
              required
              min={1}
              max={1440}
              defaultValue={policy.minutes}
            />
          </label>
          <label className="grid gap-1">
            Minimum match score (1–100)
            <input
              className={field}
              name="threshold"
              type="number"
              required
              min={1}
              max={100}
              defaultValue={policy.threshold}
            />
          </label>
        </div>
        {(
          [
            ["enabled", "Automatically group matching signals"],
            ["reopen", "Reopen resolved incidents on repeat deliveries"],
            ["cross_environment", "Allow grouping across environments"],
            ["cross_repository", "Allow grouping across repositories in this workspace"],
            [
              "ai_review",
              "Ask Claude to review the grouping during manual incident investigations",
            ],
          ] as const
        ).map(([key, label]) => (
          <label key={key}>
            <input type="checkbox" name={key} defaultChecked={policy[key]} /> {label}
          </label>
        ))}
        <button className="button justify-self-start" disabled={busy}>
          Save correlation settings
        </button>
      </form>
    </details>
  );
}

export function IncidentBoard({ ws, user }: { ws: string; user: string }) {
  const view = useAtomValue(incidentBoardFor(ws));
  const refresh = useAtomRefresh(incidentBoardFor(ws));
  const edit = useAtomSet(editIncidentFor(ws));
  const result = useAtomValue(editIncidentFor(ws));
  const detail = useAtomValue(workspaceDetailFor(ws));
  const manager = detail._tag === "Success" && can(detail.value.role, "manageRepositories");
  const data = view._tag === "Success" ? view.value : null;
  const problem = resultProblem(view) ?? resultProblem(result);
  const busy = view.waiting || result.waiting;
  const [filter, setFilter] = useState("all");
  const [selected, setSelected] = useState("");
  const [anchor, setAnchor] = useState("");
  const items = data?.items.filter((i) => filter === "all" || filter === i.status) ?? [];
  return (
    <section className="space-y-4" aria-label="Incidents">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h2 className="text-xl font-semibold">Incidents</h2>
        <div className="flex flex-wrap gap-2">
          <select
            className={field}
            aria-label="Filter incidents"
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
          >
            <option value="all">All statuses</option>
            {statuses.map((s) => (
              <option key={s} value={s}>
                {s}
              </option>
            ))}
          </select>
          <button type="button" className="button" onClick={refresh} disabled={busy}>
            Refresh incidents
          </button>
        </div>
      </div>
      {problem ? <ProblemNote problem={problem} /> : null}
      {data && manager ? (
        <Settings
          policy={data.policy}
          busy={busy}
          save={(policy) => edit({ action: "settings", policy })}
        />
      ) : null}
      {result._tag === "Success" && !busy && !problem ? <p role="status">Changes saved.</p> : null}
      {view.waiting ? <p role="status">Loading incidents…</p> : null}
      {data && !items.length ? (
        <p className={muted}>No incidents in this view. New signals appear here after ingestion.</p>
      ) : null}
      {data?.items.length === 100 ? (
        <p className={muted}>Showing the latest 100 updated incidents.</p>
      ) : null}
      {items.map((item) => {
        const first = item.timeline[0];
        if (!first) return null;
        const open = selected === item.id;
        const group = item.timeline.find((g) => g.id === anchor);
        const others = data?.items.filter((i) => i.id !== item.id) ?? [];
        return (
          <article key={item.id} className="space-y-3 rounded-lg border border-emerald-950/20 p-4">
            <button
              type="button"
              className="grid w-full cursor-pointer gap-2 text-left"
              aria-expanded={open}
              onClick={() => {
                setSelected(open ? "" : item.id);
                setAnchor("");
              }}
            >
              <span className="flex flex-wrap items-center gap-3 text-sm">
                <span className="rounded bg-emerald-950 px-2 py-1 text-white">{item.status}</span>
                <span className="font-semibold uppercase">{item.severity}</span>
                <span className={muted}>{formatTime(item.latest)}</span>
              </span>
              <span className="font-semibold break-words">{first.title}</span>
              <span className={muted}>
                {item.sources} sources · {item.groups} signal groups · {item.deliveries} deliveries
                · <span className="underline">{open ? "Hide timeline" : "View timeline"}</span>
              </span>
            </button>
            {open ? (
              <>
                <div className="flex flex-wrap items-center gap-3">
                  {manager ? (
                    <>
                      <label>
                        Status{" "}
                        <select
                          className={field}
                          aria-label="Incident status"
                          value={item.status}
                          disabled={busy}
                          onChange={(e) =>
                            edit({ action: "status", id: item.id, status: e.target.value })
                          }
                        >
                          {statuses.map((s) => (
                            <option key={s}>{s}</option>
                          ))}
                        </select>
                      </label>
                      {others.length ? (
                        <form
                          className="flex min-w-0 flex-wrap gap-2"
                          onSubmit={(e) => {
                            e.preventDefault();
                            const target = new FormData(e.currentTarget).get("target");
                            if (
                              window.confirm(
                                "Move every group into the selected incident and keep its status?",
                              )
                            )
                              edit({ action: "merge", id: item.id, target });
                          }}
                        >
                          <select
                            className={field + " min-w-0 max-w-full sm:max-w-xs"}
                            name="target"
                            required
                            defaultValue=""
                            aria-label="Merge destination"
                          >
                            <option value="">Select destination</option>
                            {others.map((o) => (
                              <option key={o.id} value={o.id}>
                                {o.timeline[0]?.title} · {o.id.slice(0, 8)}
                              </option>
                            ))}
                          </select>
                          <button className="button" disabled={busy}>
                            Merge into
                          </button>
                        </form>
                      ) : null}
                    </>
                  ) : null}
                </div>
                <h3 className="font-medium">Timeline · latest observation per signal group</h3>
                {item.groups > 50 ? <p>Showing the latest 50 groups.</p> : null}
                <ol className="space-y-4 border-l border-emerald-950/30 pl-4">
                  {item.timeline.map((g) => (
                    <li key={g.id} className="space-y-1 break-words">
                      <p className={muted}>
                        {formatTime(g.observed_at)} · {g.kind} / {g.project} · {g.full_name}
                      </p>
                      <p className="font-medium">
                        {g.title} · {g.occurrences}×
                      </p>
                      <p>Grouping reason · {g.match_reason}</p>
                      {Object.keys(g.metadata).length ? (
                        <details>
                          <summary className="cursor-pointer">Signal metadata</summary>
                          <pre className="whitespace-pre-wrap break-all text-sm">
                            {JSON.stringify(g.metadata, null, 2)}
                          </pre>
                        </details>
                      ) : null}
                      {manager ? (
                        <div className="flex flex-wrap gap-4">
                          <button
                            className="underline"
                            type="button"
                            onClick={() => setAnchor(anchor === g.id ? "" : g.id)}
                          >
                            {anchor === g.id ? "Close investigation" : "Investigate incident"} ·{" "}
                            {g.full_name}
                          </button>
                          {item.groups > 1 ? (
                            <button
                              className="underline"
                              disabled={busy}
                              type="button"
                              onClick={() => {
                                if (window.confirm("Move this group to a new open incident?"))
                                  edit({ action: "split", id: item.id, signal: g.id });
                              }}
                            >
                              Split into new incident
                            </button>
                          ) : null}
                        </div>
                      ) : null}
                    </li>
                  ))}
                </ol>
                {manager && group ? (
                  <>
                    <p className={muted}>
                      Investigation uses this signal and up to eight other linked groups from{" "}
                      {group.full_name}. Other repositories require separate investigation.
                    </p>
                    <InvestigationPanel
                      key={group.id}
                      scope={incidentScope(ws, item.id, group.id, user)}
                      repo={group.full_name}
                    />
                  </>
                ) : null}
              </>
            ) : null}
          </article>
        );
      })}
    </section>
  );
}
