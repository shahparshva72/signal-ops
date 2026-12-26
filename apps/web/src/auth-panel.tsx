import { useEffect, useState } from "react";
import { useAtomRefresh, useAtomValue } from "@effect/atom-react";
import { authConfigAtom, sessionAtom } from "./auth-atoms.ts";
import { muted, signInPath } from "./ui.tsx";
import { WorkspaceShell } from "./workspace-shell.tsx";

export function AuthPanel() {
  const session = useAtomValue(sessionAtom);
  const refresh = useAtomRefresh(sessionAtom);

  // Only the very first check replaces the panel. Later refreshes keep the
  // current view mounted so lists, filters and disclosures stay put.
  if (session._tag === "Initial")
    return (
      <section className="status-panel mb-8" role="status">
        Checking your session…
      </section>
    );
  if (session._tag === "Failure")
    return (
      <section className="status-panel mb-8">
        <h2 className="text-2xl">Session unavailable</h2>
        <p className="my-4">
          We could not verify your session. Your private data has not been loaded.
        </p>
        <button type="button" className="button" disabled={session.waiting} onClick={refresh}>
          {session.waiting ? "Checking…" : "Try again"}
        </button>
      </section>
    );
  if (session.value === null) return <SignIn />;
  return <WorkspaceShell key={session.value.user.id} user={session.value.user} />;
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
    <section className="status-panel mb-8" aria-labelledby="login-title">
      <p className="eyebrow mb-3">YOUR WORKSPACE / GITHUB</p>
      <h2 id="login-title" className="text-3xl">
        Connect the source.
      </h2>
      <p className={`mt-3 mb-6 max-w-2xl ${muted}`}>
        Sign in with GitHub, install SignalOps on the repositories you choose, and connect what
        belongs in your workspace.
      </p>
      {failed ? (
        <p role="alert" className="problem mb-4">
          Sign-in was not completed. Try again or ask your administrator to check your access.
        </p>
      ) : null}
      {config._tag === "Success" ? (
        config.value.enabled ? (
          <a className="button button-primary inline-block" href={signInPath}>
            Continue with GitHub ↗
          </a>
        ) : (
          <p className="text-sm">
            GitHub authentication is not configured. Ask your administrator to configure the GitHub
            App and allowed users.
          </p>
        )
      ) : config._tag === "Failure" ? (
        <button type="button" className="button" disabled={config.waiting} onClick={retryConfig}>
          Retry authentication configuration
        </button>
      ) : (
        <p role="status">Loading sign-in configuration…</p>
      )}
      <p className={`mt-5 text-xs ${muted}`}>
        No passwords. No broad repository scopes. Your GitHub credentials stay on the server.
      </p>
    </section>
  );
}
