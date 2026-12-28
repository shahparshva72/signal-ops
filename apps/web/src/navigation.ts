export const sections = {
  overview: { label: "Overview", group: "Monitor", description: "Your workspace, at a glance." },
  incidents: {
    label: "Incidents",
    group: "Monitor",
    description: "Triage issues and follow the evidence.",
  },
  signals: {
    label: "Signals",
    group: "Monitor",
    description: "The latest events from your connected sources.",
  },
  repositories: {
    label: "Repositories",
    group: "Workspace",
    description: "Connect source code and build repository intelligence.",
  },
  integrations: {
    label: "Integrations",
    group: "Workspace",
    description: "Bring your monitoring tools into one workspace.",
  },
  members: {
    label: "Members",
    group: "Workspace",
    description: "Manage the people who share this workspace.",
  },
  settings: {
    label: "Settings",
    group: "Manage",
    description: "Workspace preferences and administration.",
  },
  account: { label: "Account", group: "Manage", description: "Your account and session security." },
} as const;
export type Section = keyof typeof sections;

export function sectionFromHash(hash: string): Section {
  const key = hash.replace(/^#/, "");
  return Object.hasOwn(sections, key) ? (key as Section) : "overview";
}
