import { StrictMode, useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { RegistryProvider, useAtomRefresh, useAtomValue } from "@effect/atom-react";
import { Activity, ChevronDown, FolderGit2, Radio, ScanLine } from "lucide-react";
import { connectionAtom, statusAtom } from "./app-atoms";
import { sessionAtom } from "./auth-atoms";
import { AuthPanel } from "./auth-panel";
import { Brand, ThemeController, ThemeMenu } from "./app-chrome.tsx";
import { Button } from "./components/ui/button.tsx";
import "./styles.css";

function App() {
  const session = useAtomValue(sessionAtom);
  // The pitch is for visitors. Signed-in users go straight to their workspace,
  // and nothing is shown until the first session check settles so the page
  // does not flash the hero and then remove it.
  const signedIn = session._tag === "Success" && session.value !== null;
  const showHero = session._tag !== "Initial" && !signedIn;

  if (signedIn)
    return (
      <>
        <AuthPanel />
        <Footer signedIn />
      </>
    );

  return (
    <div className="mx-auto flex min-h-screen max-w-[1440px] flex-col px-5 sm:px-10 lg:px-16">
      <header className="flex h-22 items-center justify-between gap-4 border-b">
        <Brand />
        <div className="flex items-center gap-4">
          <span className="eyebrow hidden sm:block">Independent by design</span>
          <ThemeMenu />
        </div>
      </header>
      <main className="flex-1">
        {showHero ? (
          <div className="page-arrive grid items-center gap-10 py-12 lg:grid-cols-[1.2fr_0.8fr] lg:gap-20 lg:py-18">
            <section>
              <p className="eyebrow mb-7 flex items-center gap-2">
                <span className="size-1.5 rounded-full bg-primary" />
                Software intelligence. On your terms.
              </p>
              <h1 className="hero-title">
                Less noise.
                <br />
                <span className="text-primary italic">More signal.</span>
              </h1>
              <p className="mt-7 max-w-lg text-base leading-relaxed text-muted-foreground">
                Your software tells a story. Bring repositories, monitoring signals, and
                investigations together to understand what changed—and what matters.
              </p>
              <div className="mt-10 flex flex-wrap gap-x-6 gap-y-3 border-t pt-5 text-[11px] text-muted-foreground">
                <span className="flex items-center gap-2">
                  <FolderGit2 className="size-3.5" aria-hidden="true" />
                  GitHub connected
                </span>
                <span className="flex items-center gap-2">
                  <Radio className="size-3.5" aria-hidden="true" />
                  Context over noise
                </span>
                <span className="flex items-center gap-2">
                  <ScanLine className="size-3.5" aria-hidden="true" />
                  Self-hosted
                </span>
              </div>
            </section>
            <div className="space-y-6">
              <div
                className="signal-grid relative hidden h-48 items-center justify-center overflow-hidden rounded-xl border lg:flex"
                aria-hidden="true"
              >
                <div className="signal-orbit size-28" />
                <div className="signal-orbit size-48" />
                <div className="signal-orbit size-72" />
                <span className="relative grid size-12 place-items-center rounded-xl border border-primary/30 bg-card shadow-lg shadow-primary/10">
                  <Activity className="size-6 text-primary" />
                </span>
                <span className="absolute right-4 bottom-3 font-mono text-[9px] tracking-widest text-muted-foreground">
                  OBSERVE → CONNECT → UNDERSTAND
                </span>
              </div>
              <AuthPanel />
            </div>
          </div>
        ) : (
          <div className="mx-auto max-w-lg py-16">
            <AuthPanel />
          </div>
        )}
      </main>
      <Footer />
    </div>
  );
}

function Footer({ signedIn = false }: { signedIn?: boolean }) {
  return (
    <footer
      className={`flex flex-wrap items-start justify-between gap-4 border-t px-1 py-5 text-muted-foreground ${signedIn ? "mx-4 sm:mx-8 lg:ml-[280px] lg:mr-10" : ""}`}
    >
      <SystemStatus />
      <span className="eyebrow">SignalOps / Your infrastructure. Your intelligence.</span>
    </footer>
  );
}

function SystemStatus() {
  const connection = useAtomValue(connectionAtom);
  const refreshStatus = useAtomRefresh(statusAtom);
  const [open, setOpen] = useState(false);
  useEffect(() => {
    if (connection.state === "error") setOpen(true);
  }, [connection.state]);
  const label =
    connection.state === "connected"
      ? "All systems connected"
      : connection.state === "loading"
        ? "Checking connection"
        : "Connection needs attention";
  return (
    <div className="max-w-full">
      <button
        type="button"
        aria-expanded={open}
        aria-controls="system-status-details"
        className="flex items-center gap-2 rounded-sm text-xs text-muted-foreground transition-colors hover:text-foreground"
        aria-live="polite"
        onClick={() => setOpen((value) => !value)}
      >
        <span className={`status-dot ${connection.state}`} aria-hidden="true" />
        {label}
        <ChevronDown
          className={`size-3 transition-transform ${open ? "rotate-180" : ""}`}
          aria-hidden="true"
        />
      </button>
      {open ? (
        <div id="system-status-details" className="pt-3">
          <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-xs capitalize">
            <dt className="text-muted-foreground">API</dt>
            <dd>{connection.state === "connected" ? connection.data.status : "unavailable"}</dd>
            <dt className="text-muted-foreground">Database</dt>
            <dd>{connection.state === "connected" ? connection.data.database : "unavailable"}</dd>
          </dl>
          {connection.state === "error" ? (
            <p className="mt-3 max-w-sm text-xs leading-relaxed">
              The API or database is unavailable. Check service logs, apply migrations, then try
              again.
            </p>
          ) : null}
          <Button
            variant="outline"
            size="sm"
            className="mt-3"
            disabled={connection.state === "loading"}
            onClick={refreshStatus}
          >
            {connection.state === "loading" ? "Checking…" : "Check connection"}
          </Button>
        </div>
      ) : null}
    </div>
  );
}

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <RegistryProvider>
      <ThemeController />
      <App />
    </RegistryProvider>
  </StrictMode>,
);
