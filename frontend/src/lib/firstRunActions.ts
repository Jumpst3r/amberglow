/**
 * What a brand-new account is offered in place of its empty library: every
 * way in (uploads, the example shelf, a link, Zotero, the browser extension, an MCP
 * client), not just an upload button, for the reader who arrives with no
 * shared collection to start from.
 *
 * The choice of what to offer lives apart from the component so it can be
 * tested without rendering a library.
 */

export type FirstRunActionId = "upload" | "example" | "link" | "zotero" | "extension" | "mcp";

interface FirstRunState {
  /** The importer's Zotero tab is reachable: the library page handed one in. */
  canImportZotero: boolean;
  /** The extension already announced itself: nothing left to install. */
  extensionDetected: boolean;
  /** A phone viewport: no browser extensions to install, and no desktop
   *  agent to connect, so neither is offered. */
  isPhone?: boolean;
}

export interface FirstRunAction {
  id: FirstRunActionId;
  label: string;
  /** One line under the label, saying what choosing it actually does. */
  hint: string;
  /**
   * "import" opens the importer on the tab the id names; "route" navigates to
   * `to`; "reveal" unfolds a field on the page. The component maps these onto handlers; it does not decide which
   * options exist.
   */
  kind: "import" | "route" | "reveal";
  /** Set for "route" actions only. */
  to?: string;
  /** The one option that gets the filled treatment. Exactly one is primary. */
  primary?: boolean;
  /** Folded into the line of links under the two main choices. */
  secondary?: boolean;
}

const UPLOAD: FirstRunAction = {
  id: "upload",
  label: "Choose PDFs",
  hint: "Ready to read and ask about, usually within a minute.",
  kind: "import",
  primary: true,
};

const EXAMPLE: FirstRunAction = {
  id: "example",
  label: "Load the example papers",
  hint: "On scene understanding, in a collection of their own.",
  kind: "import",
};

const LINK: FirstRunAction = {
  id: "link",
  label: "Paste a link or DOI",
  hint: "An arXiv, bioRxiv or medRxiv link, or any paper's DOI.",
  kind: "reveal",
  secondary: true,
};

const ZOTERO: FirstRunAction = {
  id: "zotero",
  label: "Import from Zotero",
  hint: "Bring your existing library across, collections and all.",
  kind: "import",
  secondary: true,
};

const EXTENSION: FirstRunAction = {
  id: "extension",
  label: "Browser extension",
  hint: "Save a paper to your library from the page you found it on.",
  kind: "route",
  to: "/settings/extension",
  secondary: true,
};

const MCP: FirstRunAction = {
  id: "mcp",
  label: "Connect your agent",
  hint: "Let Claude, or any MCP client, search your library with citations.",
  kind: "route",
  to: "/settings/mcp",
  secondary: true,
};

/**
 * The options to show, in the order they should be read.
 *
 * Uploading leads because it produces a corpus of the reader's own. The
 * example collection follows it: the other way to have something to ask
 * about straight away, for a reader with no paper to hand. The rest are
 * alternatives, folded under those two, so nothing here is a checklist and
 * nothing is ever marked done.
 */
export function firstRunActions({
  canImportZotero,
  extensionDetected,
  isPhone = false,
}: FirstRunState): FirstRunAction[] {
  const actions: FirstRunAction[] = [UPLOAD, EXAMPLE, LINK];
  if (canImportZotero) actions.push(ZOTERO);
  // Neither of these can be set up from a phone: mobile browsers do not take
  // extensions, and an MCP client runs on a desktop.
  if (isPhone) return actions;
  // Offering to install something that is already installed reads as a broken
  // check. The agent option has no such signal (an MCP client cannot be
  // detected from the page), so it is always offered.
  if (!extensionDetected) actions.push(EXTENSION);
  actions.push(MCP);
  return actions;
}
