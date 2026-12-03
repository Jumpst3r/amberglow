/**
 * The way back from the discovery map to the library view the reader left.
 *
 * "Show on discovery map" leaves the library route, which unmounts the library
 * page and with it everything that made up the view: the search, the filters,
 * the sort, how far the list was scrolled, which tab of the detail pane was
 * open. The view is written down here on the way out, the map offers a "Back
 * to library" button while one is written down, and the library page puts it
 * back when that button brings the reader home.
 *
 * It is kept in sessionStorage so a reload of the map does not strand the
 * reader, and dropped the moment the library is reached any other way: a view
 * is only worth returning to until the reader has made a new one.
 */

export type LibraryDetailTab = "summary" | "notes" | "highlights" | "pdf";

export interface LibraryReturnView {
  /** The library address that was open: /library or /library/doc/<id>. */
  path: string;
  /** The collection the list was showing. */
  scope: string;
  search: string;
  filterYearFrom: number;
  filterVenues: string[];
  filterTags: string[];
  filterTaxonomyVenueIDs: number[];
  filterMissingMetadata: boolean;
  /** The kinds of work the list was narrowed to (papers, web pages, …). */
  filterKinds?: string[];
  sortField: string;
  sortDir: string;
  /** The sort a search displaced, which clearing the search puts back. */
  preSearchSort: { field: string; dir: string } | null;
  /** How many rows the list had grown to, so the scroll offset has rows under it. */
  visibleCount: number;
  scrollTop: number;
  /** The detail pane's tab, when the jump was made from an open pane. */
  detailTab: LibraryDetailTab | null;
}

/** Navigation state that tells the library page to put the saved view back. */
export const RESTORE_LIBRARY_VIEW = "restoreLibraryView";

const KEY = "library-return-view";

let source: (() => LibraryReturnView) | null = null;
let memory: LibraryReturnView | null | undefined;
const listeners = new Set<() => void>();

function read(): LibraryReturnView | null {
  if (memory !== undefined) return memory;
  try {
    const raw = sessionStorage.getItem(KEY);
    const parsed: unknown = raw ? JSON.parse(raw) : null;
    memory = parsed && typeof parsed === "object" && typeof (parsed as LibraryReturnView).path === "string"
      ? (parsed as LibraryReturnView)
      : null;
  } catch {
    memory = null;
  }
  return memory;
}

function write(view: LibraryReturnView | null) {
  if (view === null && read() === null) return;
  memory = view;
  try {
    if (view) sessionStorage.setItem(KEY, JSON.stringify(view));
    else sessionStorage.removeItem(KEY);
  } catch {
    // Storage can be unavailable; the in-memory copy still serves this visit.
  }
  listeners.forEach((l) => l());
}

/**
 * The mounted library page says how to describe its current view. Returns the
 * un-register function, for the page's unmount.
 */
export function registerLibraryViewSource(describe: () => LibraryReturnView): () => void {
  source = describe;
  return () => { if (source === describe) source = null; };
}

/**
 * Write down the library view as it is right now. Called by whatever is about
 * to leave for the map; does nothing when no library page is mounted.
 */
export function rememberLibraryView(extra: Partial<LibraryReturnView> = {}): void {
  if (!source) return;
  write({ ...source(), ...extra });
}

export function peekLibraryReturn(): LibraryReturnView | null {
  return read();
}

export function clearLibraryReturn(): void {
  write(null);
}

export function subscribeLibraryReturn(listener: () => void): () => void {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}
