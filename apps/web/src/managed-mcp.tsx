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
import { checkboxLabel, fieldLabel, formHint, formatTime, ProblemNote } from "./ui.tsx";
import { ConfirmAction, Disclosure } from "./workspace-ui.tsx";
import { Button } from "./components/ui/button.tsx";
import { Card, CardContent } from "./components/ui/card.tsx";
import { Checkbox } from "./components/ui/checkbox.tsx";
import { Input } from "./components/ui/input.tsx";
import { NativeSelect } from "./components/ui/native-select.tsx";
import { Textarea } from "./components/ui/textarea.tsx";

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
      <Button
        type="button"
        variant="outline"
        size="sm"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        {open ? "Close Sprite settings" : "Manage in Sprites"}
      </Button>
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
  const connectionForm = useRef<HTMLFormElement>(null);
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
    <Card size="sm" className="mt-3">
      <CardContent className="grid gap-3">
        <div className="flex items-center justify-between">
          <h3 className="text-sm font-semibold">Sprite monitoring</h3>
          <Button variant="outline" size="sm" type="button" onClick={() => refresh()}>
            Refresh runs
          </Button>
        </div>
        {problem ? <ProblemNote problem={problem} /> : null}
        {data && binding ? (
          <>
            {!data.enabled ? (
              <p className="text-sm text-muted-foreground">
                Sprite execution is disabled on this deployment. The local MCP bridge remains
                available.
              </p>
            ) : (
              <Disclosure
                open={!binding.profile}
                title={binding.profile ? "Replace connection" : "Connect MCP server"}
              >
                <form
                  ref={connectionForm}
                  className="grid gap-4"
                  onSubmit={(event) => {
                    event.preventDefault();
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
                  {binding.profile ? (
                    <ConfirmAction
                      trigger={
                        <Button type="button" className="justify-self-start" disabled={busy}>
                          Test connection and discover tools
                        </Button>
                      }
                      title="Replace MCP connection?"
                      description="Replace the current connection, clear the tool selection, and pause its schedule."
                      confirmLabel="Replace connection"
                      busy={busy}
                      onConfirm={() => connectionForm.current?.requestSubmit()}
                    />
                  ) : (
                    <Button type="submit" className="justify-self-start" disabled={busy}>
                      Test connection and discover tools
                    </Button>
                  )}
                </form>
              </Disclosure>
            )}
            {binding.profile ? (
              <div className="rounded-md border bg-muted/40 px-3 py-2 text-xs text-muted-foreground">
                <span className="font-medium text-foreground">{binding.profile}</span> ·{" "}
                {binding.tool || "No tool selected"} ·{" "}
                {binding.evidence_service ? (
                  <>
                    Investigation lookup · {binding.evidence_service} /{" "}
                    {binding.evidence_environment} ·{" "}
                  </>
                ) : null}
                {binding.next ? "Next run " + formatTime(binding.next) : "Manual only"}
              </div>
            ) : null}
            {binding.tools.length > 0 ? (
              <Disclosure compact title="Select tool and replace settings">
                <form
                  className="mt-2 grid gap-4"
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
                  <p className={formHint}>
                    Saving replaces all arguments and mappings. Existing values are hidden. Use a
                    read-only tool.
                  </p>
                  <label className={fieldLabel}>
                    Tool{" "}
                    <NativeSelect
                      name="tool"
                      required
                      className="w-full"
                      defaultValue={binding.tool}
                    >
                      <option disabled value="">
                        Choose a discovered tool
                      </option>
                      {binding.tools.map((tool) => (
                        <option key={tool}>{tool}</option>
                      ))}
                    </NativeSelect>
                  </label>
                  <label className={fieldLabel}>
                    Arguments (JSON)
                    <Textarea name="arguments" required defaultValue="{}" />
                  </label>
                  <Input
                    name="items"
                    aria-label="Result list path"
                    placeholder="List path, e.g. result.items · blank for root"
                  />
                  <label className={fieldLabel}>
                    Fields mapped to result paths
                    <span className={formHint + " block"}>
                      Map id and title. Optional keys include severity, fingerprint, service,
                      environment, release, trace_id, endpoint, error_type, timestamp (RFC 3339) and
                      attributes (small string map). Only map values safe for all workspace members.
                    </span>
                    <Textarea name="fields" required defaultValue={'{"id":"id","title":"title"}'} />
                  </label>
                  <label className={fieldLabel}>
                    Frequency{" "}
                    <NativeSelect className="w-full" name="minutes" defaultValue={binding.minutes}>
                      {[0, 15, 60, 360, 1440].map((n) => (
                        <option key={n} value={n}>
                          {n ? "Every " + n + " minutes" : "Manual only"}
                        </option>
                      ))}
                    </NativeSelect>
                  </label>
                  {binding.profile.startsWith("workspace:") ? (
                    <fieldset className="grid gap-3 rounded-md border bg-muted/20 p-3">
                      <legend className="px-1 text-xs font-semibold">
                        Investigation access · optional
                      </legend>
                      <p className={formHint}>
                        Enter both values to authorize your investigations to use this tool. Map
                        service, environment and timestamp. Use a read-only credential and a tool
                        declaring readOnlyHint. Leave both blank to revoke access on save.
                      </p>
                      <label className={fieldLabel}>
                        Exact service
                        <Input name="evidence_service" maxLength={128} pattern="[A-Za-z0-9_.-]+" />
                      </label>
                      <label className={fieldLabel}>
                        Exact environment
                        <Input
                          name="evidence_environment"
                          maxLength={128}
                          pattern="[A-Za-z0-9_.-]+"
                        />
                      </label>
                    </fieldset>
                  ) : null}
                  <label className={checkboxLabel}>
                    <Checkbox required name="approved" className="mt-0.5" /> I reviewed the selected
                    tool and approve read-only execution with these arguments.
                  </label>
                  {invalid ? (
                    <p role="alert" className="text-xs text-destructive">
                      Enter JSON objects for both arguments and fields.
                    </p>
                  ) : null}
                  <Button className="justify-self-start" type="submit" disabled={busy}>
                    Save monitoring settings
                  </Button>
                </form>
              </Disclosure>
            ) : null}
            {binding.tool ? (
              <Button
                variant="outline"
                size="sm"
                className="justify-self-start"
                type="button"
                disabled={busy}
                onClick={() => update({ action: "run" })}
              >
                Run now
              </Button>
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
                <label className={fieldLabel}>
                  Schedule{" "}
                  <NativeSelect className="w-full" name="minutes" defaultValue={binding.minutes}>
                    {[0, 15, 60, 360, 1440].map((n) => (
                      <option key={n} value={n}>
                        {n ? "Every " + n + " minutes" : "Manual only"}
                      </option>
                    ))}
                  </NativeSelect>
                </label>
                <Button type="submit" size="sm" disabled={busy}>
                  Update schedule
                </Button>
              </form>
            ) : null}
            {binding.next ? (
              <Button
                variant="outline"
                size="sm"
                className="justify-self-start"
                type="button"
                disabled={result.waiting}
                onClick={() => update({ action: "pause" })}
              >
                Pause future runs
              </Button>
            ) : null}
            <h4 className="font-medium">Recent runs</h4>
            {binding.runs.length === 0 ? <p className={formHint}>No executions yet.</p> : null}
            <ol aria-live="polite" className="space-y-2">
              {binding.runs.map((run) => (
                <li
                  className="border-t border-border pt-2 text-xs text-muted-foreground first:border-0 first:pt-0"
                  key={run.id}
                >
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
      </CardContent>
    </Card>
  );
}
