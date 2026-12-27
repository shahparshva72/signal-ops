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
  profiles: Schema.Array(Schema.String),
  binding: Schema.Struct({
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

export function ManagedMCP({ path, onIngest }: { path: string; onIngest: () => void }) {
  const [open, setOpen] = useState(false);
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
  const result = useAtomValue(updateFor(path));
  const [invalid, setInvalid] = useState(false);
  const problem = resultProblem(view) ?? resultProblem(result);
  const data = view._tag === "Success" ? view.value : null;
  const binding = data?.binding;
  const last = binding?.runs[0];
  const pending = last?.status === "queued" || last?.status === "running";
  const observed = useRef("");
  const busy = pending || result.waiting || view.waiting;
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
          {data.profiles.length === 0 ? (
            <p>Ask the operator to configure SPRITES_TOKEN and MCP_PROFILES.</p>
          ) : (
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
                update({
                  action: "discover",
                  profile: form.get("profile"),
                  token: form.get("token"),
                });
                event.currentTarget.reset();
              }}
            >
              <label>
                Approved server{" "}
                <select name="profile" className={field} defaultValue={binding.profile}>
                  {data.profiles.map((name) => (
                    <option key={name}>{name}</option>
                  ))}
                </select>
              </label>
              <input
                name="token"
                type="password"
                autoComplete="new-password"
                placeholder="Optional MCP token · enter again when reconnecting"
                aria-label="MCP server token"
                className={field}
              />
              <button type="submit" className="button" disabled={busy}>
                Test connection and discover tools
              </button>
            </form>
          )}
          {binding.profile ? (
            <p>
              {binding.profile} · {binding.tool || "No tool selected"} ·{" "}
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
                  <select name="tool" className={field} defaultValue={binding.tool}>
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
