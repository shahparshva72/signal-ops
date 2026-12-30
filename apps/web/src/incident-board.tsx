import { lazy, Suspense, useState } from "react";
import { useAtomRefresh, useAtomSet, useAtomValue } from "@effect/atom-react";
import { incidentBoardFor, editIncidentFor } from "./atoms.ts";
import { incidentScope, policyInput, statuses, type Board } from "./incidents.ts";
import { resultProblem } from "./auth-messages.ts";
import { workspaceDetailFor } from "./workspace-atoms.ts";
import { can } from "./workspace-permissions.ts";
import {
  Badge,
  PageHeader,
  ProblemNote,
  checkboxLabel,
  fieldLabel,
  formHint,
  formatTime,
  incidentStatusTone,
  muted,
  severityTone,
} from "./ui.tsx";
import { ConfirmAction, Disclosure } from "./workspace-ui.tsx";
import { Button } from "./components/ui/button.tsx";
import { Card, CardContent } from "./components/ui/card.tsx";
import { Checkbox } from "./components/ui/checkbox.tsx";
import { Input } from "./components/ui/input.tsx";
import { NativeSelect } from "./components/ui/native-select.tsx";

const loadInvestigationPanel = () =>
  import("./investigation-panel.tsx").then((module) => ({
    default: module.InvestigationPanel,
  }));
const InvestigationPanel = lazy(loadInvestigationPanel);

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
    <Disclosure title="Correlation settings">
      <form
        className="grid gap-3 pt-4"
        key={JSON.stringify(policy)}
        onSubmit={(e) => {
          e.preventDefault();
          save(policyInput(new FormData(e.currentTarget)));
        }}
      >
        <p className={formHint}>
          New signal groups use these workspace rules. Existing assignments stay in place. Matching
          trace IDs score 100, identical titles 75, service 35, endpoint and error type 40 each,
          release 10 and a shared attribute 15.
        </p>
        <div className="flex flex-wrap gap-4">
          <label className={fieldLabel}>
            Time window (minutes)
            <Input
              name="minutes"
              type="number"
              required
              min={1}
              max={1440}
              defaultValue={policy.minutes}
            />
          </label>
          <label className={fieldLabel}>
            Minimum match score (1–100)
            <Input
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
          <label className={checkboxLabel} key={key}>
            <Checkbox className="mt-0.5" name={key} defaultChecked={policy[key]} /> {label}
          </label>
        ))}
        <Button className="justify-self-start" disabled={busy}>
          Save correlation settings
        </Button>
      </form>
    </Disclosure>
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
  const [mergeTargets, setMergeTargets] = useState<Record<string, string>>({});
  const items = data?.items.filter((i) => filter === "all" || filter === i.status) ?? [];
  return (
    <section className="space-y-5" aria-label="Incidents">
      <PageHeader
        eyebrow="Monitor"
        title="Incidents"
        description="Triage grouped monitoring signals, follow their timelines, and investigate with repository context."
        actions={
          <>
            <NativeSelect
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
            </NativeSelect>
            <Button type="button" variant="outline" size="sm" onClick={refresh} disabled={busy}>
              Refresh incidents
            </Button>
          </>
        }
      />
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
          <Card key={item.id} size="sm">
            <CardContent className="space-y-3">
              <Button
                type="button"
                variant="ghost"
                className="flex h-auto w-full cursor-pointer flex-col items-start gap-2 whitespace-normal p-0 text-left hover:bg-transparent"
                aria-expanded={open}
                onClick={() => {
                  setSelected(open ? "" : item.id);
                  setAnchor("");
                }}
              >
                <span className="flex flex-wrap items-center gap-3 text-sm">
                  <Badge tone={incidentStatusTone(item.status)}>{item.status}</Badge>
                  <Badge tone={severityTone(item.severity)}>{item.severity}</Badge>
                  <span className={muted}>{formatTime(item.latest)}</span>
                </span>
                <span className="font-semibold break-words">{first.title}</span>
                <span className={muted}>
                  {item.sources} sources · {item.groups} signal groups · {item.deliveries}{" "}
                  deliveries ·{" "}
                  <span className="underline">{open ? "Hide timeline" : "View timeline"}</span>
                </span>
              </Button>
              {open ? (
                <>
                  <div className="flex flex-wrap items-center gap-3">
                    {manager ? (
                      <>
                        <label className={fieldLabel}>
                          Status{" "}
                          <NativeSelect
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
                          </NativeSelect>
                        </label>
                        {others.length ? (
                          <div className="flex min-w-0 flex-wrap items-center gap-2">
                            <NativeSelect
                              className="min-w-0 max-w-full sm:max-w-xs"
                              required
                              value={mergeTargets[item.id] ?? ""}
                              aria-label="Merge destination"
                              onChange={(event) =>
                                setMergeTargets((current) => ({
                                  ...current,
                                  [item.id]: event.target.value,
                                }))
                              }
                            >
                              <option value="">Select destination</option>
                              {others.map((o) => (
                                <option key={o.id} value={o.id}>
                                  {o.timeline[0]?.title} · {o.id.slice(0, 8)}
                                </option>
                              ))}
                            </NativeSelect>
                            <ConfirmAction
                              trigger={
                                <Button
                                  type="button"
                                  variant="outline"
                                  size="sm"
                                  disabled={busy || !mergeTargets[item.id]}
                                >
                                  Merge into
                                </Button>
                              }
                              title="Merge incidents?"
                              description="Move every group into the selected incident and keep its status."
                              confirmLabel="Merge incidents"
                              busy={busy}
                              onConfirm={() => {
                                const target = mergeTargets[item.id];
                                if (target) edit({ action: "merge", id: item.id, target });
                              }}
                            />
                          </div>
                        ) : null}
                      </>
                    ) : null}
                  </div>
                  <h3 className="font-medium">Timeline · latest observation per signal group</h3>
                  {item.groups > 50 ? (
                    <p className="text-xs text-muted-foreground">Showing the latest 50 groups.</p>
                  ) : null}
                  <ol className="space-y-4 border-l border-border pl-4">
                    {item.timeline.map((g) => (
                      <li key={g.id} className="space-y-1 break-words">
                        <p className={muted}>
                          {formatTime(g.observed_at)} · {g.kind} / {g.project} · {g.full_name}
                        </p>
                        <p className="font-medium">
                          {g.title} · {g.occurrences}×
                        </p>
                        <p className="text-xs text-muted-foreground">
                          Grouping reason · {g.match_reason}
                        </p>
                        {Object.keys(g.metadata).length ? (
                          <Disclosure compact title="Signal metadata" className="bg-muted/30">
                            <pre className="mt-2 whitespace-pre-wrap break-all text-sm">
                              {JSON.stringify(g.metadata, null, 2)}
                            </pre>
                          </Disclosure>
                        ) : null}
                        {manager ? (
                          <div className="flex flex-wrap gap-4">
                            <Button
                              variant="link"
                              size="sm"
                              className="h-auto px-0"
                              type="button"
                              onClick={() => {
                                void loadInvestigationPanel();
                                setAnchor(anchor === g.id ? "" : g.id);
                              }}
                            >
                              {anchor === g.id ? "Close investigation" : "Investigate incident"} ·{" "}
                              {g.full_name}
                            </Button>
                            {item.groups > 1 ? (
                              <ConfirmAction
                                trigger={
                                  <Button
                                    variant="link"
                                    size="sm"
                                    className="h-auto px-0"
                                    disabled={busy}
                                    type="button"
                                  >
                                    Split into new incident
                                  </Button>
                                }
                                title="Split signal group?"
                                description="Move this group to a new open incident."
                                confirmLabel="Split incident"
                                busy={busy}
                                onConfirm={() =>
                                  edit({ action: "split", id: item.id, signal: g.id })
                                }
                              />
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
                      <Suspense fallback={<p role="status">Loading investigation…</p>}>
                        <InvestigationPanel
                          key={group.id}
                          scope={incidentScope(ws, item.id, group.id, user)}
                          repo={group.full_name}
                        />
                      </Suspense>
                    </>
                  ) : null}
                </>
              ) : null}
            </CardContent>
          </Card>
        );
      })}
    </section>
  );
}
