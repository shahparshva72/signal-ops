import { useLayoutEffect } from "react";
import { useAtomSet, useAtomValue } from "@effect/atom-react";
import { Activity, Monitor, Moon, Sun } from "lucide-react";
import { themeAtom } from "./app-atoms.ts";
import { readTheme, resolveTheme, themeKey, type Theme } from "./theme.ts";

export function Brand() {
  return (
    <a href="/" className="brand" aria-label="SignalOps home">
      <span className="brand-mark">
        <Activity className="size-4" aria-hidden="true" />
      </span>
      SignalOps
      <span className="ml-0.5 size-1 rounded-full bg-primary" aria-hidden="true" />
    </a>
  );
}

export function ThemeController() {
  const theme = useAtomValue(themeAtom);
  const setTheme = useAtomSet(themeAtom);
  useLayoutEffect(() => {
    const media = window.matchMedia("(prefers-color-scheme: dark)");
    const apply = () =>
      document.documentElement.classList.toggle(
        "dark",
        resolveTheme(theme, media.matches) === "dark",
      );
    const sync = (event: StorageEvent) => {
      if (event.key === themeKey || event.key === null)
        setTheme(readTheme(() => window.localStorage));
    };
    apply();
    media.addEventListener("change", apply);
    window.addEventListener("storage", sync);
    return () => {
      media.removeEventListener("change", apply);
      window.removeEventListener("storage", sync);
    };
  }, [theme, setTheme]);
  return null;
}

export function ThemeMenu() {
  const theme = useAtomValue(themeAtom);
  const setTheme = useAtomSet(themeAtom);
  const choose = (value: Theme) => {
    setTheme(value);
    try {
      window.localStorage.setItem(themeKey, value);
    } catch {
      return;
    }
  };
  return (
    <div
      role="group"
      aria-label="Color theme"
      className="flex items-center rounded-md border bg-muted/50 p-0.5"
    >
      {(
        [
          ["light", "Light", Sun],
          ["dark", "Dark", Moon],
          ["system", "System", Monitor],
        ] as const
      ).map(([value, label, Icon]) => {
        const active = theme === value;
        return (
          <button
            key={value}
            type="button"
            aria-pressed={active}
            title={label}
            onClick={() => choose(value)}
            className={`flex h-7 items-center gap-1.5 rounded px-2 text-xs transition-colors ${
              active
                ? "bg-background font-medium text-foreground shadow-sm"
                : "text-muted-foreground hover:text-foreground"
            }`}
          >
            <Icon className="size-3.5" aria-hidden="true" />
            <span className="hidden sm:inline">{label}</span>
          </button>
        );
      })}
    </div>
  );
}
