/** jsonb does not keep key order, so sections are shown in a fixed reading order. */
const sectionOrder = [
  "product",
  "architecture",
  "directories",
  "workflows",
  "endpoints",
  "database",
  "dependencies",
  "authentication",
  "references",
];
export const orderedSections = (memory: Readonly<Record<string, string>>) =>
  Object.entries(memory).sort(([a], [b]) => {
    const rank = (key: string) => sectionOrder.indexOf(key) + 1 || sectionOrder.length + 1;
    return rank(a) - rank(b) || a.localeCompare(b);
  });
