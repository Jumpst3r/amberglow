import type { SortField } from "../types/library";

// ── Which columns the library table shows ─────────────────────
//
// Two different questions decide a column: does the reader *want* it, and does
// it *fit*. They are answered separately. The reader's choice is durable and
// lives in localStorage; the fit is recomputed from the list's measured width
// on every resize, because the same window gives the list 60% less room the
// moment the detail pane docks beside it.
//
// A column the reader chose but that cannot fit is not silently forgotten — it
// stays selected, and the column menu says it is out of room, so widening the
// window (or closing the detail pane) brings it straight back.

export type ColumnId =
  | "authors"
  | "venue"
  | "type"
  | "year"
  | "cites"
  | "tags"
  | "collection"
  | "added";

export interface ColumnSpec {
  id: ColumnId;
  label: string;
  /** Column header sorts by this field. Undefined columns are not sortable. */
  sort?: SortField;
  /** The grid track this column asks for. */
  track: string;
  /** Roughly what the track costs in px, for the fit calculation. */
  cost: number;
  /** Longer form for the column menu, where there is room to explain. */
  hint?: string;
}

/** Every optional column, in the order they appear left to right in the table. */
export const LIBRARY_COLUMNS: ColumnSpec[] = [
  // Authors read "Seto et al." and venues their short form ("CCS", "IEEE
  // S&P"), so neither needs the share of the row a full author list or a
  // proceedings title once did; the title gets it back.
  // The authors track has a floor: as a bare fraction of what the title left
  // it, it fell to ~70px once the detail pane docked and "Seto et al." read
  // "Vasw… et al.". The floor is what the fit already budgets for it.
  { id: "authors",    label: "Authors",    sort: "authors",    track: "minmax(7.5rem, 1.05fr)", cost: 140 },
  // "Source" rather than "Venue": a report's institution, a book's
  // publisher and a web page's site sit in it as well as a paper's venue.
  { id: "venue",      label: "Source",     sort: "venue",      track: "minmax(0, 0.95fr)", cost: 110, hint: "Venue, publisher or site" },
  { id: "type",       label: "Type",                           track: "minmax(0, 7.5rem)", cost: 110, hint: "Paper, report, book, web page…" },
  // The two numeric columns are sized by their heading, not their contents: a
  // year is four digits and a cited-by count rarely five, but "YEAR" and
  // "CITED" are set in tracked-out mono caps and come with a sort arrow, and
  // the track has to hold that without clipping the word.
  { id: "year",       label: "Year",       sort: "year",       track: "3.75rem",           cost: 60 },
  { id: "cites",      label: "Cited",      sort: "citations",  track: "4.25rem",           cost: 68, hint: "Times cited" },
  { id: "tags",       label: "Tags",                           track: "minmax(0, 1fr)",    cost: 130 },
  { id: "collection", label: "Collection", sort: "collection", track: "minmax(0, 11rem)",  cost: 132 },
  { id: "added",      label: "Added",      sort: "created",    track: "5.5rem",            cost: 90, hint: "When you added it" },
];

/** What a fresh library shows: the bibliographic spine, plus where a paper lives. */
export const DEFAULT_COLUMNS: ColumnId[] = ["authors", "venue", "year", "cites", "collection"];

/**
 * Which columns are given up first when the list narrows.
 *
 * Read backwards, this is the order they are fought for: a paper without its
 * authors is barely identified, so authors go last; tags and the date added
 * are the first to go, being the ones a reader can most easily do without at
 * a glance.
 */
const KEEP_PRIORITY: ColumnId[] = ["authors", "year", "venue", "collection", "cites", "added", "type", "tags"];

/**
 * The slot at the end of every row: the read-later flag and the row's own
 * menu, side by side. Exported so the tests can assert the shape of the track
 * list without restating a number that belongs to the layout.
 */
export const ACTIONS_TRACK = "3.5rem";

/** Title, the row-actions slot, row padding and the grid gaps. */
const BASE_COST = 328;
const SELECT_COL_COST = 36;

const STORAGE_KEY = "lib-columns";

export function loadColumns(): ColumnId[] {
  if (typeof localStorage === "undefined") return DEFAULT_COLUMNS;
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (!raw) return DEFAULT_COLUMNS;
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed)) return DEFAULT_COLUMNS;
    // Keep the canonical left-to-right order regardless of what was stored, so
    // the table's column order is a property of the table, not of click order.
    const chosen = new Set(parsed.filter((v): v is string => typeof v === "string"));
    return LIBRARY_COLUMNS.filter((c) => chosen.has(c.id)).map((c) => c.id);
  } catch {
    return DEFAULT_COLUMNS;
  }
}

export function saveColumns(columns: ColumnId[]): void {
  try { localStorage.setItem(STORAGE_KEY, JSON.stringify(columns)); } catch { /* ignore */ }
}

export interface ColumnFit {
  /** The columns actually rendered, in table order. */
  visible: ColumnId[];
  /** Chosen but dropped for want of room. */
  hidden: ColumnId[];
  /** The grid track list shared by the header strip and every row. */
  gridTemplate: string;
}

/**
 * Fit the chosen columns into `listWidth`.
 *
 * Greedy in keep-priority order rather than a straight truncation: dropping a
 * wide column frees room for two narrow ones, and a reader who wants the year
 * and the cited-by count should get both rather than lose them to the venue
 * that happened to sit between them.
 *
 * `listWidth <= 0` means "not measured yet" — the first paint assumes a
 * desktop-width list so the table does not flash a two-column stub.
 */
export function fitColumns(
  chosen: ColumnId[],
  listWidth: number,
  withSelectCol: boolean,
  /** Widths the reader dragged columns to, in px; these replace the default track. */
  widths: Partial<Record<ColumnId, number>> = {},
): ColumnFit {
  const wanted = LIBRARY_COLUMNS.filter((c) => chosen.includes(c.id));
  const measured = listWidth > 0;
  const budget = measured ? listWidth : Number.POSITIVE_INFINITY;

  let used = BASE_COST + (withSelectCol ? SELECT_COL_COST : 0);
  const keep = new Set<ColumnId>();
  for (const id of KEEP_PRIORITY) {
    const spec = wanted.find((c) => c.id === id);
    if (!spec) continue;
    const cost = widths[id] ?? spec.cost;
    if (used + cost <= budget) { keep.add(id); used += cost; }
  }

  const visible = wanted.filter((c) => keep.has(c.id)).map((c) => c.id);
  const hidden = wanted.filter((c) => !keep.has(c.id)).map((c) => c.id);

  const gridTemplate = [
    withSelectCol ? "1.6rem" : null,
    "minmax(0, 4fr)", // title — the column the eye actually scans
    ...LIBRARY_COLUMNS.filter((c) => keep.has(c.id)).map((c) => (widths[c.id] ? `${widths[c.id]}px` : c.track)),
    ACTIONS_TRACK, // the read-later flag and the row's own menu
  ].filter(Boolean).join(" ");

  return { visible, hidden, gridTemplate };
}

/** Label for a column id, for menus and tooltips. */
export function columnLabel(id: ColumnId): string {
  return LIBRARY_COLUMNS.find((c) => c.id === id)?.label ?? id;
}
