/**
 * The settings sections, and how a URL names one. A module of its own because
 * a component file that also exports constants loses fast refresh.
 */

export type SettingsTabId =
  | "account"
  | "usage"
  | "profile"
  | "appearance"
  | "mcp"
  | "extension"
  | "integrations"
  | "data";

/** The headings the navigation is sorted under. */
type SettingsGroupId = "you" | "preferences" | "connections" | "privacy";

export const SETTINGS_GROUPS: { id: SettingsGroupId; label: string }[] = [
  { id: "you", label: "You" },
  { id: "preferences", label: "Preferences" },
  { id: "connections", label: "Connections" },
  { id: "privacy", label: "Privacy" },
];

interface SettingsTabDef {
  id: SettingsTabId;
  group: SettingsGroupId;
  label: string;
  /** A few words under the label in the phone's index of sections. */
  hint: string;
  /** One sentence under the section's title, saying what it is for. */
  description: string;
}

/**
 * In the order the navigation shows them, so the arrow keys walk the list the
 * way it reads.
 */
export const SETTINGS_TABS: SettingsTabDef[] = [
  {
    id: "account", group: "you", label: "Account",
    hint: "Sign-in, sessions",
    description: "How you sign in and where we email you.",
  },
  {
    id: "usage", group: "you", label: "Usage",
    hint: "AI credits, storage",
    description: "Your AI credits this month and when they renew, and what your library is storing.",
  },
  {
    id: "profile", group: "you", label: "Profile",
    hint: "Name, field, venues",
    description: "Your name and research field.",
  },
  {
    id: "appearance", group: "preferences", label: "Appearance",
    hint: "Theme, text, highlights",
    description: "How the app looks. These follow your account to every device you sign in on.",
  },
  {
    id: "integrations", group: "preferences", label: "Importing",
    hint: "Auto-filing, metadata sources",
    description: "Filing and metadata lookups.",
  },
  {
    id: "mcp", group: "connections", label: "MCP server",
    hint: "Connect an AI agent",
    description: "Lets an AI agent search and read your library over the Model Context Protocol.",
  },
  {
    id: "extension", group: "connections", label: "Browser extension",
    hint: "Save papers as you read",
    description: "Save papers from your browser. One key per browser.",
  },
  {
    id: "data", group: "privacy", label: "Data & privacy",
    hint: "Export, logging, delete",
    description: "Take your library with you, choose what is logged, or close your account.",
  },
];

export const DEFAULT_SETTINGS_TAB: SettingsTabId = "account";

/** Retired tab ids, kept so old links still resolve: "connected" was the MCP
 *  server and the browser extension together; "citations" was the add-in
 *  keys, which the browser extension's list now shows; "ai-credits" is now
 *  part of Usage, and is in emails already sent. */
const RETIRED_TABS: Record<string, SettingsTabId> = {
  connected: "mcp",
  citations: "extension",
  "ai-credits": "usage",
};

export function isSettingsTab(value: string | undefined): value is SettingsTabId {
  return SETTINGS_TABS.some((t) => t.id === value);
}

/** The live tab an id names, following a retired id to its replacement. */
export function resolveSettingsTab(value: string | undefined): SettingsTabId | undefined {
  if (isSettingsTab(value)) return value;
  return value ? RETIRED_TABS[value] : undefined;
}

/**
 * The tab a settings URL names, if any.
 *
 * `/settings/appearance` is the appearance tab; `/settings` and an unknown tab
 * both fall through to the default, so a stale link opens Settings rather than
 * an error.
 */
export function settingsTabFromPath(pathname: string): SettingsTabId | undefined {
  if (!pathname.startsWith("/settings/")) return undefined;
  const candidate = pathname.slice("/settings/".length).split("/")[0];
  return resolveSettingsTab(candidate);
}
