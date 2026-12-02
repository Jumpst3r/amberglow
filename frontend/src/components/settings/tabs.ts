/**
 * The settings sections, and how a URL names one.
 *
 * Their own module so the shell stays a component file: the tab list is also
 * read by the router-facing helpers, and a page that exports constants beside
 * its component loses fast refresh.
 */

export type SettingsTabId =
  | "account"
  | "profile"
  | "appearance"
  | "mcp"
  | "extension"
  | "citations"
  | "integrations"
  | "data";

/** The headings the navigation is sorted under. */
export type SettingsGroupId = "you" | "preferences" | "connections" | "privacy";

export const SETTINGS_GROUPS: { id: SettingsGroupId; label: string }[] = [
  { id: "you", label: "You" },
  { id: "preferences", label: "Preferences" },
  { id: "connections", label: "Connections" },
  { id: "privacy", label: "Privacy" },
];

export interface SettingsTabDef {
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
    hint: "Sign-in, storage, sessions",
    description: "How you sign in, where we email you, and what your library is storing.",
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
  // The Word & Google Docs tab ("citations") is hidden until that feature is
  // ready to ship. The tab, its page and its id are intact: restore this entry
  // to bring it back.
  //   {
  //     id: "citations", group: "connections", label: "Word & Google Docs",
  //     hint: "Cite while you write",
  //     description: "Cite your library while you write.",
  //   },
  {
    id: "data", group: "privacy", label: "Data & privacy",
    hint: "Export, logging, delete",
    description: "Take your library with you, choose what is logged, or close your account.",
  },
];

export const DEFAULT_SETTINGS_TAB: SettingsTabId = "account";

/**
 * Tab ids that used to exist, and where they go now.
 *
 * The MCP server and the browser extension shared one "Connected apps" tab.
 * They are separate features with separate setup flows, and pairing them put
 * two of the app's headline capabilities two clicks deep behind a name that
 * described neither. Links to the old id still resolve.
 */
const RETIRED_TABS: Record<string, SettingsTabId> = {
  connected: "mcp",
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
