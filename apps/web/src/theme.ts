export type Theme = "light" | "dark" | "system";
export const themeKey = "signalops.theme.v1";

export function readTheme(storage: () => Pick<Storage, "getItem"> | undefined): Theme {
  try {
    const value = storage()?.getItem(themeKey);
    return value === "light" || value === "dark" ? value : "system";
  } catch {
    return "system";
  }
}

export const resolveTheme = (theme: Theme, prefersDark: boolean) =>
  theme === "system" ? (prefersDark ? "dark" : "light") : theme;
