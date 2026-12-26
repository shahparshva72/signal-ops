import { useRef, useState } from "react";
import { useAtomRefresh, useAtomSet, useAtomValue } from "@effect/atom-react";
import { logoutAllAtom, revokeSessionAtom, sessionsAtom } from "./auth-atoms.ts";
import { resultProblem } from "./auth-messages.ts";
import { ProblemNote, formatTime, muted } from "./ui.tsx";

export function AccountSettings() {
  return (
    <section aria-labelledby="account-title">
      <p className="eyebrow mb-2">ACCOUNT</p>
      <h2 id="account-title" className="workspace-title text-3xl">
        Session security
      </h2>
      <p className={`my-4 max-w-2xl text-sm ${muted}`}>
        Sessions expire after inactivity and have a fixed maximum lifetime. Revoke access to a
        browser below.
      </p>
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
  const [confirming, setConfirming] = useState(false);
  const logoutAllButton = useRef<HTMLButtonElement>(null);
  const cancelConfirm = () => {
    setConfirming(false);
    requestAnimationFrame(() => logoutAllButton.current?.focus());
  };
  const revokeProblem = resultProblem(revokeResult);
  const logoutAllProblem = resultProblem(logoutAllResult);

  return (
    <div className="mt-6 max-w-3xl">
      {sessions._tag === "Success" ? (
        <ul className="mb-5 divide-y divide-emerald-950/15 border-y border-emerald-950/15">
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
              <button
                type="button"
                className="button button-danger"
                disabled={revokeResult.waiting}
                onClick={() => {
                  setRevoking(session.id);
                  revoke({ id: session.id, current: session.current });
                }}
              >
                {revokeResult.waiting && revoking === session.id ? "Revoking…" : "Revoke"}
              </button>
            </li>
          ))}
        </ul>
      ) : sessions._tag === "Failure" ? (
        <button type="button" className="button mb-4" disabled={sessions.waiting} onClick={refresh}>
          Retry loading sessions
        </button>
      ) : (
        <p className="mb-4" role="status">
          Loading sessions…
        </p>
      )}
      {revokeProblem && !revokeResult.waiting ? (
        <ProblemNote problem={revokeProblem} className="mb-4" />
      ) : null}
      {confirming ? (
        <div
          className="flex flex-wrap items-center gap-3 text-sm"
          role="group"
          aria-label="Confirm signing out everywhere"
        >
          <span>Sign out of every browser, including this one?</span>
          <button
            type="button"
            className="button button-danger"
            disabled={logoutAllResult.waiting}
            onClick={() => logoutAll()}
          >
            {logoutAllResult.waiting ? "Signing out…" : "Sign out everywhere"}
          </button>
          <button
            type="button"
            className="button"
            disabled={logoutAllResult.waiting}
            onClick={cancelConfirm}
          >
            Cancel
          </button>
        </div>
      ) : (
        <button
          ref={logoutAllButton}
          type="button"
          className="button button-danger"
          onClick={() => setConfirming(true)}
        >
          Sign out all browsers
        </button>
      )}
      {logoutAllProblem && !logoutAllResult.waiting ? (
        <ProblemNote problem={logoutAllProblem} className="mt-3" />
      ) : null}
    </div>
  );
}
