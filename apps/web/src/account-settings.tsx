import { useState } from "react";
import { useAtomRefresh, useAtomSet, useAtomValue } from "@effect/atom-react";
import { logoutAllAtom, revokeSessionAtom, sessionsAtom } from "./auth-atoms.ts";
import { resultProblem } from "./auth-messages.ts";
import { PageHeader, ProblemNote, formatTime, muted } from "./ui.tsx";
import { ConfirmAction } from "./workspace-ui.tsx";
import { Button } from "./components/ui/button.tsx";

export function AccountSettings() {
  return (
    <section aria-labelledby="account-title" className="space-y-7">
      <PageHeader
        eyebrow="Account"
        title="Session security"
        titleID="account-title"
        description="Sessions expire after inactivity and have a fixed maximum lifetime. Revoke access to a browser below."
      />
      <SessionManagement />
    </section>
  );
}

function SessionManagement() {
  const sessions = useAtomValue(sessionsAtom);
  const refresh = useAtomRefresh(sessionsAtom);
  const revoke = useAtomSet(revokeSessionAtom);
  const revokeResult = useAtomValue(revokeSessionAtom);
  const logoutAll = useAtomSet(logoutAllAtom);
  const logoutAllResult = useAtomValue(logoutAllAtom);
  const [revoking, setRevoking] = useState<string | null>(null);
  const revokeProblem = resultProblem(revokeResult);
  const logoutAllProblem = resultProblem(logoutAllResult);

  return (
    <div className="mt-6 max-w-3xl">
      {sessions._tag === "Success" ? (
        <ul className="mb-5 divide-y divide-border border-y border-border">
          {sessions.value.map((session) => (
            <li
              key={session.id}
              className="flex flex-wrap items-center justify-between gap-3 py-3 text-sm"
            >
              <span>
                <span className="font-medium">
                  {session.current ? "This browser" : "Another browser"}
                </span>
                <span className={`mt-1 block text-xs ${muted}`}>
                  Signed in{" "}
                  <time dateTime={session.created_at}>{formatTime(session.created_at)}</time>
                  {" · "}Last active{" "}
                  <time dateTime={session.last_seen_at}>{formatTime(session.last_seen_at)}</time>
                  {" · "}Expires{" "}
                  <time dateTime={session.expires_at}>{formatTime(session.expires_at)}</time>
                </span>
              </span>
              <Button
                type="button"
                variant="destructive"
                size="sm"
                disabled={revokeResult.waiting}
                onClick={() => {
                  setRevoking(session.id);
                  revoke({ id: session.id, current: session.current });
                }}
              >
                {revokeResult.waiting && revoking === session.id ? "Revoking…" : "Revoke"}
              </Button>
            </li>
          ))}
        </ul>
      ) : sessions._tag === "Failure" ? (
        <Button
          type="button"
          variant="outline"
          className="mb-4"
          disabled={sessions.waiting}
          onClick={refresh}
        >
          Retry loading sessions
        </Button>
      ) : (
        <p className="mb-4" role="status">
          Loading sessions…
        </p>
      )}
      {revokeProblem && !revokeResult.waiting ? (
        <ProblemNote problem={revokeProblem} className="mb-4" />
      ) : null}
      <ConfirmAction
        trigger={
          <Button type="button" variant="destructive">
            Sign out all browsers
          </Button>
        }
        title="Sign out of every browser?"
        description="This ends every active SignalOps session for your account, including this browser."
        confirmLabel="Sign out everywhere"
        pendingLabel="Signing out…"
        busy={logoutAllResult.waiting}
        onConfirm={() => logoutAll()}
      />
      {logoutAllProblem && !logoutAllResult.waiting ? (
        <ProblemNote problem={logoutAllProblem} className="mt-3" />
      ) : null}
    </div>
  );
}
