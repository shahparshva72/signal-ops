import { useLayoutEffect } from "react";
import { useAtomSet, useAtomValue } from "@effect/atom-react";
import { Activity, Monitor, Moon, Sun } from "lucide-react";
import { themeAtom } from "./atoms.ts";
import { readTheme, resolveTheme, themeKey, type Theme } from "./theme.ts";
import { Button } from "./components/ui/button.tsx";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "./components/ui/dropdown-menu.tsx";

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
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" size="icon" aria-label="Choose color theme">
          <Sun className="size-4 dark:hidden" aria-hidden="true" />
          <Moon className="hidden size-4 dark:block" aria-hidden="true" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        <DropdownMenuLabel>Appearance</DropdownMenuLabel>
        <DropdownMenuSeparator />
        <DropdownMenuRadioGroup value={theme} aria-label="Color theme">
          {(
            [
              ["light", "Light", Sun],
              ["dark", "Dark", Moon],
              ["system", "System", Monitor],
            ] as const
          ).map(([value, label, Icon]) => (
            <DropdownMenuRadioItem key={value} value={value} onSelect={() => choose(value)}>
              <Icon className="size-4" aria-hidden="true" />
              {label}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
