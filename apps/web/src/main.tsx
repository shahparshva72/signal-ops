import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { RegistryProvider, useAtomRefresh, useAtomValue } from "@effect/atom-react";
import { connectionAtom, statusAtom } from "./atoms";
import { sessionAtom } from "./auth-atoms";
import { AuthPanel } from "./auth-panel";
import "./styles.css";

function App() {
  const session = useAtomValue(sessionAtom);
  // The pitch is for visitors. Signed-in users go straight to their workspace,
  // and nothing is shown until the first session check settles so the page
  // does not flash the hero and then remove it.
  const signedIn = session._tag === "Success" && session.value !== null;
  const showHero = session._tag !== "Initial" && !signedIn;

  return (
    <div className="min-h-screen px-6 py-8 md:px-14 md:py-10">
      <header className="flex items-center justify-between border-b border-white/15 pb-7">
        <a href="/" className="brand" aria-label="SignalOps home">
          <span className="brand-mark" aria-hidden="true">
            〰
          </span>{" "}
          SignalOps
        </a>
        <span className="eyebrow hidden sm:block">Your infrastructure. Your intelligence.</span>
        <span className="tag">SELF-HOSTED</span>
      </header>
      <main className="mx-auto max-w-7xl">
        {showHero ? (
          <section className="hero grid gap-12 py-20 md:grid-cols-[1.4fr_1fr] md:py-28">
            <div>
              <p className="eyebrow mb-7 text-lime-200">CONTROL ROOM / 001</p>
              <h1>
                Less noise.
                <br />
                <span>More signal.</span>
              </h1>
              <p className="mt-7 max-w-lg text-lg leading-relaxed text-stone-300">
                A foundation for understanding your software. Observe what matters, investigate what
                changed, and keep the whole picture in view.
              </p>
            </div>
            <div className="signal-art" aria-hidden="true">
              <div className="orbit orbit-one" />
              <div className="orbit orbit-two" />
              <div className="orbit orbit-three" />
              <div className="signal-core" />
              <span className="signal-coordinate">SIGNAL / ONLINE BY DESIGN</span>
            </div>
          </section>
        ) : (
          <div className="h-10" />
        )}
        <AuthPanel />
        <footer className="flex flex-wrap items-start justify-between gap-4 py-9 text-sm text-stone-300">
          <SystemStatus />
          <span className="eyebrow">SIGNALOPS / FOUNDATION</span>
        </footer>
      </main>
    </div>
  );
}

function SystemStatus() {
  const connection = useAtomValue(connectionAtom);
  const refreshStatus = useAtomRefresh(statusAtom);
  const label =
    connection.state === "connected"
      ? "All systems connected"
      : connection.state === "loading"
        ? "Checking connection"
        : "Connection needs attention";

  return (
    <details className="system-status" open={connection.state === "error" ? true : undefined}>
      <summary>
        <span className={`status-dot ${connection.state}`} aria-hidden="true" />
        <span role="status" aria-live="polite">
          {label}
        </span>
      </summary>
      <dl>
        <dt>API</dt>
        <dd>{connection.state === "connected" ? connection.data.status : "unavailable"}</dd>
        <dt>Database</dt>
        <dd>{connection.state === "connected" ? connection.data.database : "unavailable"}</dd>
      </dl>
      {connection.state === "error" ? (
        <p className="mt-3 max-w-sm">
          The API or database is unavailable. Check service logs, apply migrations, then try again.
        </p>
      ) : null}
      <button
        type="button"
        className="button mt-3"
        disabled={connection.state === "loading"}
        onClick={refreshStatus}
      >
        {connection.state === "loading" ? "Checking…" : "Check connection"}
      </button>
    </details>
  );
}

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <RegistryProvider>
      <App />
    </RegistryProvider>
  </StrictMode>,
);
