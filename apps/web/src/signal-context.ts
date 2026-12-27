import { orderedSections } from "./analysis-sections.ts";

// Exact word overlap is a navigation hint, never a diagnosis.
export function signalContext(title: string, memory: Readonly<Record<string, string>>) {
  const words = new Set(title.toLowerCase().match(/[\p{L}\p{N}]{4,}/gu) ?? []);
  for (const word of ["error", "failed", "created", "resolved", "firing", "with", "from"])
    words.delete(word);
  return orderedSections(memory)
    .map(([section, value]) => {
      const tokens = new Set(
        (section + " " + value).toLowerCase().match(/[\p{L}\p{N}]{4,}/gu) ?? [],
      );
      const matches = [...words].filter((word) => tokens.has(word));
      return { section, value, matches };
    })
    .sort((a, b) => b.matches.length - a.matches.length);
}
