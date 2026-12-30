import { useAtomValue, useAtomSet } from "@effect/atom-react";
import { Effect, Schema } from "effect";
import { Atom } from "effect/reactivity";
import { whenSignedIn, withSession } from "./auth-atoms.ts";
import { requestJson } from "./api.ts";
import { mutateJson } from "./workspace-api.ts";
import { resultProblem } from "./auth-messages.ts";
import { fieldLabel, formHint, ProblemNote } from "./ui.tsx";
import { Disclosure } from "./workspace-ui.tsx";
import { Button } from "./components/ui/button.tsx";
import { Card, CardContent } from "./components/ui/card.tsx";
import { Input } from "./components/ui/input.tsx";
import { Textarea } from "./components/ui/textarea.tsx";

const Policy = Schema.Struct({
  hosts: Schema.Array(Schema.String),
  packages: Schema.Array(Schema.String),
  sources: Schema.Number,
  daily: Schema.Number,
  global_daily: Schema.Number,
});
const Access = Schema.Struct({ operator: Schema.Boolean, enabled: Schema.Boolean, policy: Policy });
export const policyFor = Atom.family((path: string) =>
  Atom.make((get) =>
    whenSignedIn<typeof Access.Type | null>(get, requestJson(Access, path + "/mcp-policy"), null),
  ).pipe(Atom.refreshOnWindowFocus),
);
const saveFor = Atom.family((path: string) =>
  Atom.fn<typeof Policy.Type>()((body, { registry }) =>
    withSession(registry, (csrf) =>
      mutateJson(Policy, path + "/mcp-policy", "PUT", csrf, body),
    ).pipe(Effect.tap(() => Effect.sync(() => registry.refresh(policyFor(path))))),
  ),
);

export function ExecutionPolicy({ path }: { path: string }) {
  const access = useAtomValue(policyFor(path));
  const save = useAtomSet(saveFor(path));
  const saved = useAtomValue(saveFor(path));
  const issue = resultProblem(access) ?? resultProblem(saved);
  if (access._tag !== "Success" || !access.value)
    return issue ? <ProblemNote problem={issue} /> : null;
  const { policy, operator, enabled } = access.value;
  return (
    <Card size="sm" className="my-4">
      <CardContent className="space-y-2">
        <p className="text-sm">
          Managed MCP · {enabled ? "Available" : "Disabled on this deployment"} · {policy.sources}{" "}
          sources and {policy.daily} runs per workspace per UTC day
        </p>
        {operator ? (
          <Disclosure title="Deployment-wide MCP policy">
            <form
              className="grid gap-3 pt-3"
              onSubmit={(event) => {
                event.preventDefault();
                const data = new FormData(event.currentTarget);
                const entries = (key: string) => [
                  ...new Set(
                    String(data.get(key))
                      .split("\n")
                      .map((x) => x.trim())
                      .filter(Boolean),
                  ),
                ];
                save({
                  hosts: entries("hosts").map((x) => x.toLowerCase()),
                  packages: entries("packages"),
                  sources: Number(data.get("sources")),
                  daily: Number(data.get("daily")),
                  global_daily: Number(data.get("global_daily")),
                });
              }}
            >
              <p className={formHint}>
                Applies to every workspace. Only approve trusted public hosts and reviewed packages.
                A blank list grants no access. Discovery and scheduled jobs count toward both daily
                limits.
              </p>
              <label className={fieldLabel}>
                Allowed hostnames · one per line
                <Textarea
                  name="hosts"
                  defaultValue={policy.hosts.join("\n")}
                  placeholder="mcp.example.org"
                />
              </label>
              <label className={fieldLabel}>
                Allowed package versions · one per line
                <Textarea
                  name="packages"
                  defaultValue={policy.packages.join("\n")}
                  placeholder="@team/server@1.2.3 or team-server==1.2.3"
                />
              </label>
              <label className={fieldLabel}>
                MCP sources per workspace{" "}
                <Input
                  required
                  type="number"
                  name="sources"
                  min={1}
                  max={100}
                  defaultValue={policy.sources}
                />
              </label>
              <label className={fieldLabel}>
                Daily runs per workspace{" "}
                <Input
                  required
                  type="number"
                  name="daily"
                  min={1}
                  max={10000}
                  defaultValue={policy.daily}
                />
              </label>
              <label className={fieldLabel}>
                Daily runs across all workspaces{" "}
                <Input
                  required
                  type="number"
                  name="global_daily"
                  min={1}
                  max={100000}
                  defaultValue={policy.global_daily}
                />
              </label>
              <Button className="justify-self-start" type="submit" disabled={saved.waiting}>
                Save execution policy
              </Button>
              {issue ? (
                <ProblemNote problem={issue} />
              ) : saved._tag === "Success" ? (
                <p role="status">Policy saved.</p>
              ) : null}
            </form>
          </Disclosure>
        ) : (
          <p className={formHint}>
            The deployment operator approves server hostnames and package versions.
          </p>
        )}
      </CardContent>
    </Card>
  );
}
