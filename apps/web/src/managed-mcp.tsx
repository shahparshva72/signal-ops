import { resetOnSuccess } from "./form-submit.ts";
import { ConnectionFields, connectionInput } from "./mcp-connection.tsx";
import { useEffect, useRef, useState } from "react";
import { useAtomRefresh, useAtomSet, useAtomValue } from "@effect/atom-react";
import { Effect, Schema } from "effect";
import { Atom } from "effect/reactivity";
import { requestJson } from "./api.ts";
import { whenSignedIn, withSession } from "./auth-atoms.ts";
import { resultProblem } from "./auth-messages.ts";
import { mutateJson } from "./workspace-api.ts";
import { field, muted, formatTime, ProblemNote } from "./ui.tsx";

const View = Schema.Struct({
  enabled: Schema.Boolean,
  profiles: Schema.Array(Schema.String),
  binding: Schema.Struct({
    evidence_service: Schema.optional(Schema.String),
    evidence_environment: Schema.optional(Schema.String),
    profile: Schema.String,
    tool: Schema.String,
    tools: Schema.Array(Schema.String),
    minutes: Schema.Number,
    next: Schema.NullOr(Schema.String),
    runs: Schema.Array(
      Schema.Struct({
        id: Schema.String,
        action: Schema.String,
        status: Schema.String,
        created_at: Schema.String,
        records: Schema.Number,
        failure: Schema.NullOr(Schema.String),
      }),
    ),
  }),
});
const viewFor = Atom.family((path: string) =>
  Atom.make((get) => whenSignedIn<typeof View.Type | null>(get, requestJson(View, path), null)),
);
const updateFor = Atom.family((path: string) =>
  Atom.fn<Record<string, unknown>>()((body, { registry }) =>
    withSession(registry, (csrf) =>
      mutateJson(Schema.Struct({ id: Schema.String }), path, "POST", csrf, body),
    ).pipe(Effect.tap(() => Effect.sync(() => registry.refresh(viewFor(path))))),
  ),
);

export function ManagedMCP({
  path,
  onIngest,
  initial = false,
}: {
  path: string;
  onIngest: () => void;
  initial?: boolean;
}) {
  const [open, setOpen] = useState(initial);
  return (
    <div className="my-2">
      <button type="button" className="button" aria-expanded={open} onClick={() => setOpen(!open)}>
        {open ? "Close Sprite settings" : "Manage in Sprites"}
      </button>
      {open ? <Panel path={path} onIngest={onIngest} /> : null}
    </div>
  );
}

function Panel({ path, onIngest }: { path: string; onIngest: () => void }) {
  const view = useAtomValue(viewFor(path));
  const refresh = useAtomRefresh(viewFor(path));
  const update = useAtomSet(updateFor(path));
  const connect = useAtomSet(updateFor(path), { mode: "promiseExit" });
  const result = useAtomValue(updateFor(path));
  const [invalid, setInvalid] = useState(false);
  const problem = resultProblem(view) ?? resultProblem(result);
  const data = view._tag === "Success" ? view.value : null;
  const binding = data?.binding;
  const last = binding?.runs[0];
  const pending = data?.enabled && (last?.status === "queued" || last?.status === "running");
  const observed = useRef("");
  const busy = !data?.enabled || pending || result.waiting || view.waiting;
  useEffect(() => {
    if (!pending || view.waiting) return;
    const timer = window.setTimeout(refresh, 5000);
    return () => window.clearTimeout(timer);
  }, [pending, view, refresh]);
  useEffect(() => {
    if (last?.status === "queued" || last?.status === "running") observed.current = last.id;
    if (
      last?.status === "completed" &&
      last.action !== "discover" &&
      observed.current === last.id
    ) {
      observed.current = "";
      onIngest();
    }
  }, [last?.id, last?.status, last?.action, onIngest]);
  return (
    <div className="mt-3 grid gap-3 rounded border border-emerald-950/20 p-4 text-sm">
      <div className="flex items-center justify-between">
        <strong>Sprite monitoring</strong>
        <button className="button" type="button" onClick={() => refresh()}>
          Refresh runs
        </button>
      </div>
      {problem ? <ProblemNote problem={problem} /> : null}
      {data && binding ? (
        <>
          {!data.enabled ? (
            <p>
              Sprite execution is disabled on this deployment. The local MCP bridge remains
              available.
            </p>
          ) : (
            <details open={!binding.profile}>
              <summary className="cursor-pointer font-medium">
                {binding.profile ? "Replace connection" : "Connect MCP server"}
              </summary>{" "}
              <form
                className="grid gap-2"
                onSubmit={(event) => {
                  event.preventDefault();
                  if (
                    binding.profile &&
                    !window.confirm(
                      "Replace the current connection, clear the tool selection and pause its schedule?",
                    )
                  )
                    return;
                  const form = new FormData(event.currentTarget);
                  void resetOnSuccess(
                    event.currentTarget,
                    connect({
                      action: "discover",
                      ...connectionInput(form),
                    }),
                  );
                }}
              >
                <ConnectionFields profiles={data.profiles} />
                <button type="submit" className="button" disabled={busy}>
                  Test connection and discover tools
                </button>
              </form>
            </details>
          )}
          {binding.profile ? (
            <p>
              {binding.profile} · {binding.tool || "No tool selected"} ·{" "}
              {binding.evidence_service && (
                <span>
                  Investigation lookup · {binding.evidence_service} / {binding.evidence_environment}{" "}
                  ·{" "}
                </span>
              )}
              {binding.next ? "Next run " + formatTime(binding.next) : "Manual only"}
            </p>
          ) : null}
          {binding.tools.length > 0 ? (
            <details>
              <summary className="cursor-pointer">Select tool and replace settings</summary>
              <form
                className="mt-2 grid gap-2"
                key={binding.profile + binding.tool + binding.minutes}
                onSubmit={(event) => {
                  event.preventDefault();
                  const form = new FormData(event.currentTarget);
                  try {
                    const args: unknown = JSON.parse(String(form.get("arguments")));
                    const fields: unknown = JSON.parse(String(form.get("fields")));
                    if (
                      !args ||
                      !fields ||
                      typeof args !== "object" ||
                      typeof fields !== "object" ||
                      Array.isArray(args) ||
                      Array.isArray(fields)
                    )
                      throw new Error();
                    setInvalid(false);
                    update({
                      action: "save",
                      approved: form.has("approved"),
                      evidence_service: String(form.get("evidence_service") ?? "").trim(),
                      evidence_environment: String(form.get("evidence_environment") ?? "").trim(),
                      tool: form.get("tool"),
                      minutes: Number(form.get("minutes")),
                      items: form.get("items"),
                      fields,
                      arguments: args,
                    });
                  } catch {
                    setInvalid(true);
                  }
                }}
              >
                <p className={muted}>
                  Saving replaces all arguments and mappings. Existing values are hidden. Use a
                  read-only tool.
                </p>
                <label>
                  Tool{" "}
                  <select name="tool" required className={field} defaultValue={binding.tool}>
                    <option disabled value="">
                      Choose a discovered tool
                    </option>
                    {binding.tools.map((tool) => (
                      <option key={tool}>{tool}</option>
                    ))}
                  </select>
                </label>
                <label>
                  Arguments (JSON)
                  <textarea
                    name="arguments"
                    required
                    className={field + " block w-full"}
                    defaultValue="{}"
                  />
                </label>
                <input
                  className={field}
                  name="items"
                  aria-label="Result list path"
                  placeholder="List path, e.g. result.items · blank for root"
                />
                <label>
                  Fields mapped to result paths
                  <span className={muted + " block text-sm"}>
                    Map id and title. Optional keys include severity, fingerprint, service,
                    environment, release, trace_id, endpoint, error_type, timestamp (RFC 3339) and
                    attributes (small string map). Only map values safe for all workspace members.
                  </span>
                  <textarea
                    className={field + " block w-full"}
                    name="fields"
                    required
                    defaultValue={'{"id":"id","title":"title"}'}
                  />
                </label>
                <label>
                  Frequency{" "}
                  <select className={field} name="minutes" defaultValue={binding.minutes}>
                    {[0, 15, 60, 360, 1440].map((n) => (
                      <option key={n} value={n}>
                        {n ? "Every " + n + " minutes" : "Manual only"}
                      </option>
                    ))}
                  </select>
                </label>
                {binding.profile.startsWith("workspace:") ? (
                  <fieldset className="grid gap-2 rounded border p-3">
                    <legend>Investigation access · optional</legend>
                    <p className={muted}>
                      Enter both values to authorize your investigations to use this tool. Map
                      service, environment and timestamp. Use a read-only credential and a tool
                      declaring readOnlyHint. Leave both blank to revoke access on save.
                    </p>
                    <label>
                      Exact service
                      <input
                        className={field}
                        name="evidence_service"
                        maxLength={128}
                        pattern="[A-Za-z0-9_.\-]+"
                      />
                    </label>
                    <label>
                      Exact environment
                      <input
                        className={field}
                        name="evidence_environment"
                        maxLength={128}
                        pattern="[A-Za-z0-9_.\-]+"
                      />
                    </label>
                  </fieldset>
                ) : null}
                <label>
                  <input type="checkbox" required name="approved" /> I reviewed the selected tool
                  and approve read-only execution with these arguments.
                </label>
                {invalid ? (
                  <p role="alert">Enter JSON objects for both arguments and fields.</p>
                ) : null}
                <button className="button" type="submit" disabled={busy}>
                  Save monitoring settings
                </button>
              </form>
            </details>
          ) : null}
          {binding.tool ? (
            <button
              className="button"
              type="button"
              disabled={busy}
              onClick={() => update({ action: "run" })}
            >
              Run now
            </button>
          ) : null}
          {binding.tool ? (
            <form
              key={binding.minutes}
              className="flex flex-wrap gap-2 items-center"
              onSubmit={(event) => {
                event.preventDefault();
                update({
                  action: "frequency",
                  minutes: Number(new FormData(event.currentTarget).get("minutes")),
                });
              }}
            >
              <label>
                Schedule{" "}
                <select className={field} name="minutes" defaultValue={binding.minutes}>
                  {[0, 15, 60, 360, 1440].map((n) => (
                    <option key={n} value={n}>
                      {n ? "Every " + n + " minutes" : "Manual only"}
                    </option>
                  ))}
                </select>
              </label>
              <button className="button" type="submit" disabled={busy}>
                Update schedule
              </button>
            </form>
          ) : null}
          {binding.next ? (
            <button
              className="button"
              type="button"
              disabled={result.waiting}
              onClick={() => update({ action: "pause" })}
            >
              Pause future runs
            </button>
          ) : null}
          <h4 className="font-medium">Recent runs</h4>
          {binding.runs.length === 0 ? <p>No executions yet.</p> : null}
          <ol aria-live="polite">
            {binding.runs.map((run) => (
              <li className="border-t border-emerald-950/10 py-2" key={run.id}>
                {formatTime(run.created_at)} · {run.action} · {run.status}{" "}
                {run.failure
                  ? run.failure.replaceAll("_", " ")
                  : run.status === "completed"
                    ? "· " + run.records + (run.action === "discover" ? " tools" : " records")
                    : ""}
              </li>
            ))}
          </ol>
        </>
      ) : null}
    </div>
  );
}
