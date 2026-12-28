import { lazy, Suspense, useEffect, useState } from "react";
import { useAtomRefresh, useAtomValue } from "@effect/atom-react";
import { ArrowUpRight, GitBranch, LockKeyhole } from "lucide-react";
import { authConfigAtom, sessionAtom } from "./auth-atoms.ts";
import { LoadingState, ProblemNote, signInPath } from "./ui.tsx";
import { Button } from "./components/ui/button.tsx";
import { Card, CardContent, CardHeader, CardTitle } from "./components/ui/card.tsx";

const WorkspaceShell = lazy(() =>
  import("./workspace-shell.tsx").then((module) => ({ default: module.WorkspaceShell })),
);

export function AuthPanel() {
  const session = useAtomValue(sessionAtom);
  const refresh = useAtomRefresh(sessionAtom);

  // Only the very first check replaces the panel. Later refreshes keep the
  // current view mounted so lists, filters and disclosures stay put.
  if (session._tag === "Initial") return <LoadingState label="Checking your session…" />;
  if (session._tag === "Failure")
    return (
      <Card>
        <CardHeader>
          <CardTitle role="heading" aria-level={2}>
            Session unavailable
          </CardTitle>
        </CardHeader>
        <CardContent className="space-y-4">
          <p className="text-sm text-muted-foreground">
            We could not verify your session. Your private data has not been loaded.
          </p>
          <Button variant="outline" disabled={session.waiting} onClick={refresh}>
            {session.waiting ? "Checking…" : "Try again"}
          </Button>
        </CardContent>
      </Card>
    );
  if (session.value === null) return <SignIn />;
  return (
    <Suspense
      fallback={
        <div className="mx-auto max-w-3xl p-8">
          <LoadingState label="Opening workspace…" />
        </div>
      }
    >
      <WorkspaceShell key={session.value.user.id} user={session.value.user} />
    </Suspense>
  );
}

function SignIn() {
  const config = useAtomValue(authConfigAtom);
  const retryConfig = useAtomRefresh(authConfigAtom);
  // Read the failure flag once, then drop it from the address bar so a reload
  // or a shared link does not show a stale error.
  const [failed] = useState(() => new URLSearchParams(window.location.search).has("auth_error"));
  useEffect(() => {
    const url = new URL(window.location.href);
    if (!url.searchParams.has("auth_error")) return;
    url.searchParams.delete("auth_error");
    window.history.replaceState(null, "", url);
  }, []);

  return (
    <Card aria-labelledby="login-title" className="shadow-xs">
      <CardHeader>
        <p className="eyebrow mb-2">Your workspace starts here</p>
        <CardTitle
          role="heading"
          aria-level={2}
          id="login-title"
          className="text-xl tracking-tight"
        >
          Connect the source.
        </CardTitle>
        <p className="mt-2 text-sm leading-relaxed text-muted-foreground">
          Sign in with GitHub, choose your repositories, and bring the right context into view.
        </p>
      </CardHeader>
      <CardContent>
        {failed ? (
          <ProblemNote
            problem={{
              message:
                "Sign-in was not completed. Try again or ask your administrator to check your access.",
              reauthorize: false,
            }}
            className="mb-4"
          />
        ) : null}
        {config._tag === "Success" ? (
          config.value.enabled ? (
            <Button asChild className="h-10 w-full">
              <a href={signInPath}>
                <GitBranch className="size-4" aria-hidden="true" />
                Continue with GitHub
                <ArrowUpRight className="ml-auto size-4" aria-hidden="true" />
              </a>
            </Button>
          ) : (
            <p className="rounded-md border border-warning/25 bg-warning/5 p-3 text-xs leading-relaxed text-muted-foreground">
              GitHub authentication is not configured. Ask your administrator to configure the
              GitHub App and allowed users.
            </p>
          )
        ) : config._tag === "Failure" ? (
          <Button variant="outline" disabled={config.waiting} onClick={retryConfig}>
            Retry authentication configuration
          </Button>
        ) : (
          <p role="status" className="text-xs text-muted-foreground">
            Loading sign-in configuration…
          </p>
        )}
        <div className="mt-5 flex items-start gap-2 border-t pt-4 text-[11px] leading-relaxed text-muted-foreground">
          <LockKeyhole className="mt-0.5 size-3 shrink-0" aria-hidden="true" />
          <p>
            No passwords. No broad repository scopes.
            <br />
            Your GitHub credentials stay on the server.
          </p>
        </div>
      </CardContent>
    </Card>
  );
}
