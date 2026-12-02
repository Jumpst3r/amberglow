import type { DiscoveryItem } from "./discovery";

/**
 * Discovery's top picks as rows in the library.
 *
 * A few papers the ranking made a confident case for are pinned above the
 * reader's own: in "All papers" the best across their collections, inside a
 * collection that collection's own. The server decides which (see
 * backend/user/library_picks.go); this module holds what the client needs to
 * ask for them and to fit them into the library's one list.
 */

/** A pick, and the collection it was picked for: the shelf an import files
 *  it on, and the feed an answer about it is recorded against. */
export interface LibraryPick extends DiscoveryItem {
  collection: string;
}

export interface LibraryPicksResponse {
  enabled: boolean;
  items: LibraryPick[];
  /** A ranking pass for one of these shelves is queued: the strip may fill
   *  once it lands. */
  pending?: boolean;
}

/** Which picks a shelf asks for: every collection ("All papers") or one. */
export type PickScope = { kind: "all" } | { kind: "collection"; collection: string };

/** Everything the list is doing that the picks must stay out of the way of. */
export interface PickScopeContext {
  filterCollection: string;
  /** A query or a facet is narrowing the list: it has its own order to answer for. */
  narrowed: boolean;
  bulkMode: boolean;
}

/**
 * The picks a shelf shows, or null when it shows none. Only the reader's own
 * shelves carry them: Read later, Uncategorized, Archive and Trash are lists
 * with a job of their own, and a shared collection is someone else's shelf.
 */
export function pickScope({ filterCollection, narrowed, bulkMode }: PickScopeContext): PickScope | null {
  if (narrowed || bulkMode) return null;
  if (!filterCollection) return { kind: "all" };
  if (filterCollection.startsWith("__") || filterCollection.startsWith("shared:")) return null;
  return { kind: "collection", collection: filterCollection };
}

export function pickScopeKey(scope: PickScope | null): string {
  if (!scope) return "";
  return scope.kind === "all" ? "*" : `=${scope.collection}`;
}

export function libraryPicksUrl(scope: PickScope): string {
  return scope.kind === "all"
    ? "/api/user/library-picks"
    : `/api/user/library-picks?collection=${encodeURIComponent(scope.collection)}`;
}

// ── One cursor over picks and papers ─────────────────────────────────────
// The library's keyboard cursor and the pane's previous/next walk one list of
// ids. A pick has no document id, so it walks under its DOI with a prefix no
// document id can carry.

const PICK_PREFIX = "pick:";

export function pickNavId(doi: string): string {
  return PICK_PREFIX + doi.toLowerCase();
}

export function isPickNavId(id: string | null | undefined): id is string {
  return !!id && id.startsWith(PICK_PREFIX);
}

export function pickDoiFromNavId(id: string): string {
  return id.slice(PICK_PREFIX.length);
}

export function pickKey(p: Pick<LibraryPick, "doi">): string {
  return p.doi.toLowerCase();
}

/** The shelf a pick is for, by its own name ("Robustness", not "ML/Robustness"). */
export function pickShelfLabel(collection: string): string {
  if (!collection) return "Unfiled";
  return collection.split("/").pop() || collection;
}

/** Discover's feed for the collection a pick came from. */
export function discoverFeedUrl(collection: string): string {
  return `/library/citations?collection=${encodeURIComponent(collection)}`;
}

// ── Impressions ──────────────────────────────────────────────────────────
// A pick retires from the library after it has been on screen on a few days.
// The server counts a day once however often it hears about it; the client
// only spares it the repeats, remembering which picks it already reported
// today. Browser storage is a convenience here, so every access is guarded.

const IMPRESSIONS_KEY = "lib-pick-impressions";

function today(now: Date): string {
  return now.toISOString().slice(0, 10);
}

/** The DOIs among `dois` not yet reported today, recording them as reported. */
export function unreportedToday(dois: string[], now = new Date()): string[] {
  const day = today(now);
  let seen: string[] = [];
  try {
    const raw = window.localStorage.getItem(IMPRESSIONS_KEY);
    const parsed = raw ? (JSON.parse(raw) as { day?: string; dois?: string[] }) : null;
    if (parsed?.day === day && Array.isArray(parsed.dois)) seen = parsed.dois;
  } catch {
    // No storage: report everything; the server counts the day once anyway.
  }
  const fresh = dois.map((d) => d.toLowerCase()).filter((d) => !seen.includes(d));
  if (fresh.length > 0) {
    try {
      window.localStorage.setItem(IMPRESSIONS_KEY, JSON.stringify({ day, dois: [...seen, ...fresh].slice(-50) }));
    } catch {
      // Best effort.
    }
  }
  return fresh;
}

// ── The switch, across the app ───────────────────────────────────────────
// Settings and the library each change it; whichever did tells the other, so
// turning picks off in Settings clears the strip behind the dialog at once.

const PREF_EVENT = "library-picks-pref";

export function announceLibraryPicksPref(on: boolean): void {
  window.dispatchEvent(new CustomEvent<boolean>(PREF_EVENT, { detail: on }));
}

export function onLibraryPicksPref(fn: (on: boolean) => void): () => void {
  const handler = (e: Event) => fn((e as CustomEvent<boolean>).detail);
  window.addEventListener(PREF_EVENT, handler);
  return () => window.removeEventListener(PREF_EVENT, handler);
}

// ── Picks the reader has since brought in ────────────────────────────────
// A pick imported in one press arrives under its own DOI. One the reader
// imported themselves — a PDF dropped on the library, the upload page, the
// extension — may carry another DOI for the same work, or none until its
// metadata resolves, so its title is matched too. Mirrors heldTitleKey in
// backend/user/discovery_held.go.

/** Below this many words a title alone says nothing ("Introduction"). */
const HELD_TITLE_MIN_WORDS = 4;

export function heldTitleKey(title: string | null | undefined): string {
  const t = (title ?? "").toLowerCase().replace(/[^\p{L}\p{N}]+/gu, " ").trim();
  return t.split(" ").length >= HELD_TITLE_MIN_WORDS ? t : "";
}

/** The picks a paper in `docs` already stands for, by DOI or by title. */
export function picksHeldIn(
  picks: LibraryPick[],
  docs: { doi?: string | null; description?: string | null }[],
): LibraryPick[] {
  if (picks.length === 0 || docs.length === 0) return [];
  const dois = new Set<string>();
  const titles = new Set<string>();
  for (const d of docs) {
    const doi = d.doi?.trim().toLowerCase();
    if (doi) dois.add(doi);
    const t = heldTitleKey(d.description);
    if (t) titles.add(t);
  }
  return picks.filter((p) => {
    if (dois.has(pickKey(p))) return true;
    const t = heldTitleKey(p.title);
    return !!t && titles.has(t);
  });
}
