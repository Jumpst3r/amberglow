/**
 * Where the phone's Discover tab is, and where it was.
 *
 * On a phone the Discover tab is one screen narrowed by a row of chips
 * (DiscoverPhoneShell): All, Watching, then each collection with papers
 * waiting. Each chip is an address the app already had — "All" is the
 * discovery root, a collection is its feed, Watching is its own page — so
 * links from the inbox, the sidebar and other people keep working, and the
 * chips are only a way of moving between them.
 *
 * A tab bar that forgot which chip you were on would drop you on "All" every
 * time you came back from the library, so the tab remembers the last one,
 * the way a native tab keeps its own stack. Kept in localStorage as a
 * per-device habit; every access is guarded, because a private window or
 * blocked storage must only cost the memory.
 */

export type DiscoverSegment = "collections" | "watching";

const KEY = "discover.last";
export const DISCOVER_PATH = "/library/citations";
export const WATCHING_PATH = "/library/watches";

/** A chip on the Discover tab: everything, Watching, or one collection. */
export type DiscoverChip = { kind: "all" } | { kind: "watching" } | { kind: "collection"; name: string };

export const chipKey = (c: DiscoverChip): string =>
  c.kind === "collection" ? `c:${c.name}` : c.kind;

/** The chip an address belongs to, or null when it is not under Discover. */
export function chipOf(path: string, search: string): DiscoverChip | null {
  if (path.startsWith(WATCHING_PATH)) return { kind: "watching" };
  if (!path.startsWith(DISCOVER_PATH)) return null;
  const params = new URLSearchParams(search);
  // "" is the unfiled bucket, so presence is what counts.
  const name = params.get("collection");
  return name === null ? { kind: "all" } : { kind: "collection", name };
}

/** The address a chip opens. */
export function chipUrl(c: DiscoverChip): string {
  if (c.kind === "watching") return WATCHING_PATH;
  if (c.kind === "all") return DISCOVER_PATH;
  return `${DISCOVER_PATH}?collection=${encodeURIComponent(c.name)}`;
}

let current: string | null = null;

/** The address of the chip the reader was last on. */
export function lastDiscoverUrl(): string {
  if (current !== null) return current;
  try {
    const stored = localStorage.getItem(KEY);
    // Only an address the chips could have written is taken back.
    current = stored && chipOf(stored.split("?")[0], stored.includes("?") ? stored.slice(stored.indexOf("?")) : "")
      ? stored
      : DISCOVER_PATH;
  } catch {
    current = DISCOVER_PATH;
  }
  return current;
}

/** Remember the chip on screen (not its search, sort or open paper). */
export function rememberDiscoverChip(c: DiscoverChip): void {
  const url = chipUrl(c);
  if (current === url) return;
  current = url;
  try { localStorage.setItem(KEY, url); } catch { /* storage blocked: memory only */ }
}

/** The part of Discover a path belongs to, or null when it is not under it. */
export function discoverSegmentOf(path: string): DiscoverSegment | null {
  if (path.startsWith(WATCHING_PATH)) return "watching";
  if (path.startsWith(DISCOVER_PATH)) return "collections";
  return null;
}

/** Where the Discover tab leads: the chip that was last open. */
export function discoverTabTarget(): string {
  return lastDiscoverUrl();
}
