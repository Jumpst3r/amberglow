import type { TopicWatch } from "../hooks/useTopicWatches";
import type { FollowedAuthor } from "../hooks/useFollowedAuthors";

// ── The watching page ──────────────────────────────────────────
//
// Topic watches and followed authors, read as one list of the work they
// turned up. The server merges the two stores (a paper that matched a watch
// and was written by a followed author is one row with two sources); the
// narrowing, ordering and counting the page does on top of that is here, as
// plain functions, so it can be tested without a page.

/** One reason a paper is on the page. */
export interface WatchlistSource {
  kind: "topic" | "author";
  watch_id?: number;
  query?: string;
  author_id?: string;
  name?: string;
  /** The watch's collection; always null for an author, whose follow is not
   *  tied to any one collection. */
  collection: string | null;
}

export interface WatchlistItem {
  doi: string;
  title: string;
  authors: string;
  pub_year: string;
  pub_date: string;
  venue: string;
  venue_type: string;
  /** -1 when unknown. */
  cited_by: number;
  first_seen_at: string;
  sources: WatchlistSource[];
  /** Found since the reader's previous visit to the page. */
  is_new: boolean;
}

export interface WatchlistWatch extends TopicWatch {
  /** Matches found since the previous visit. */
  new: number;
}

export interface WatchlistAuthor extends FollowedAuthor {
  /** Their recent papers on the page, and how many arrived since the previous visit. */
  works: number;
  new: number;
}

export interface Watchlist {
  watches: WatchlistWatch[];
  authors: WatchlistAuthor[];
  items: WatchlistItem[];
  since?: string;
  unseen: number;
  max_watches: number;
  max_authors: number;
}

export const EMPTY_WATCHLIST: Watchlist = {
  watches: [], authors: [], items: [], unseen: 0, max_watches: 20, max_authors: 100,
};

/** The page's three views. */
export type WatchView = "new" | "topics" | "authors";
export type WatchSort = "found" | "published" | "cited";

/**
 * What the list of papers can be narrowed by. Deliberately little: one topic
 * or one author (the sidebar and each row's chips set it), words, and — only
 * when arriving from a collection's discovery feed — that collection.
 */
export interface WatchFilters {
  /** One watch, by id. */
  topic: number | null;
  /** One followed author, by OpenAlex id. */
  author: string | null;
  /** One collection ("" is the unfiled bucket); null for any. */
  collection: string | null;
  query: string;
}

export const NO_WATCH_FILTERS: WatchFilters = {
  topic: null, author: null, collection: null, query: "",
};

export function hasWatchFilters(f: WatchFilters): boolean {
  return f.topic !== null || f.author !== null || f.collection !== null || f.query.trim() !== "";
}

export const WATCH_SORT_LABELS: Record<WatchSort, string> = {
  found: "Newest finds",
  published: "Publication date",
  cited: "Most cited",
};

const DAY_MS = 86_400_000;

const fold = (s: string) => s.normalize("NFKD").replace(/[̀-ͯ]/g, "").toLowerCase();

function matchesQuery(item: WatchlistItem, query: string): boolean {
  const words = fold(query).split(/\s+/).filter(Boolean);
  if (words.length === 0) return true;
  const hay = fold([
    item.title, item.authors, item.venue, item.pub_year, item.doi,
    ...item.sources.map((s) => s.query ?? s.name ?? ""),
  ].join(" \n "));
  return words.every((w) => hay.includes(w));
}

/** The papers that pass `f`, in the order they came. */
export function filterWatchlist(items: readonly WatchlistItem[], f: WatchFilters): WatchlistItem[] {
  return items.filter((it) => {
    if (f.topic !== null && !it.sources.some((s) => s.kind === "topic" && s.watch_id === f.topic)) return false;
    if (f.author !== null && !it.sources.some((s) => s.kind === "author" && s.author_id === f.author)) return false;
    if (f.collection !== null && !it.sources.some((s) => s.kind === "topic" && s.collection === f.collection)) return false;
    return matchesQuery(it, f.query);
  });
}

/** A paper's publication date as a sortable string; year alone sorts as its first day. */
function publishedKey(it: WatchlistItem): string {
  return it.pub_date || (it.pub_year ? `${it.pub_year}-00-00` : "");
}

export function sortWatchlist(items: readonly WatchlistItem[], sort: WatchSort): WatchlistItem[] {
  const out = [...items];
  const byFound = (a: WatchlistItem, b: WatchlistItem) =>
    b.first_seen_at.localeCompare(a.first_seen_at) || publishedKey(b).localeCompare(publishedKey(a)) || a.doi.localeCompare(b.doi);
  if (sort === "published") {
    out.sort((a, b) => publishedKey(b).localeCompare(publishedKey(a)) || byFound(a, b));
  } else if (sort === "cited") {
    out.sort((a, b) => b.cited_by - a.cited_by || byFound(a, b));
  } else {
    out.sort(byFound);
  }
  return out;
}

export interface WatchlistGroup {
  key: "new" | "earlier";
  label: string;
  items: WatchlistItem[];
}

/**
 * The list cut at the reader's previous visit. Only the "recently found"
 * order is cut: under any other order the two halves would interleave, and a
 * heading over a group that is not contiguous is a lie.
 */
export function groupWatchlist(items: WatchlistItem[], sort: WatchSort): WatchlistGroup[] {
  if (sort !== "found") return items.length ? [{ key: "earlier", label: "", items }] : [];
  const fresh = items.filter((it) => it.is_new);
  if (fresh.length === 0) return items.length ? [{ key: "earlier", label: "", items }] : [];
  const rest = items.filter((it) => !it.is_new);
  const groups: WatchlistGroup[] = [{ key: "new", label: "New since your last visit", items: fresh }];
  if (rest.length) groups.push({ key: "earlier", label: "Earlier", items: rest });
  return groups;
}

/**
 * The shelf a paper is filed on when it is added from the page: the
 * collection of the topic it matched (the one asked for, when the page is
 * narrowed to a collection). A paper found only through a followed author has
 * no shelf of its own and goes to the library unfiled.
 */
export function watchItemCollection(item: WatchlistItem, filters?: Pick<WatchFilters, "collection">): string {
  const topics = item.sources.filter((s) => s.kind === "topic" && s.collection != null);
  if (filters?.collection != null && topics.some((s) => s.collection === filters.collection)) return filters.collection;
  return topics[0]?.collection ?? "";
}

/**
 * The collections a verdict on a paper is recorded against, so it leaves the
 * page and those collections' feeds together: each watch's collection, or the
 * unfiled bucket for an author's paper alone (the author list skips a paper
 * with a verdict in any collection).
 */
export function watchItemVerdictCollections(item: WatchlistItem): string[] {
  const topics = [...new Set(item.sources.filter((s) => s.kind === "topic").map((s) => s.collection ?? ""))];
  return topics.length ? topics : [""];
}

/**
 * A watch's standing, in plain words, only when the reader needs to know or
 * do something: "ok" says nothing at all.
 */
export type WatchStatus = "ok" | "pending" | "paused" | "orphaned" | "error";

export function watchStatus(w: WatchlistWatch, knownCollections: ReadonlySet<string> | null): WatchStatus {
  if (w.paused) return "paused";
  if (knownCollections && !knownCollections.has(w.collection)) return "orphaned";
  if (w.last_error) return "error";
  if (!w.checked_at) return "pending";
  return "ok";
}

// ── The page's address ─────────────────────────────────────────
//
// Which view is open and what it is narrowed to live in the URL, so the
// sidebar, a notification and a reload all land on the same thing.

export const WATCHES_PATH = "/library/watches";

export interface WatchLocation {
  view: WatchView;
  topic: number | null;
  author: string | null;
  collection: string | null;
  /** Words the papers are searched for. */
  q: string;
  sort: WatchSort;
  /** Open the "watch a topic" dialog, for this collection when one is named. */
  compose: boolean;
}

const VIEWS: WatchView[] = ["new", "topics", "authors"];
const SORTS: WatchSort[] = ["found", "published", "cited"];

export function parseWatchLocation(params: URLSearchParams): WatchLocation {
  const view = params.get("view") as WatchView | null;
  const topic = Number(params.get("topic"));
  const sort = params.get("sort") as WatchSort | null;
  return {
    view: view && VIEWS.includes(view) ? view : "new",
    topic: Number.isInteger(topic) && topic > 0 ? topic : null,
    author: params.get("author")?.trim().toUpperCase() || null,
    // "" is the unfiled bucket, so presence is what counts.
    collection: params.has("collection") ? params.get("collection") : null,
    q: params.get("q") ?? "",
    sort: sort && SORTS.includes(sort) ? sort : "found",
    compose: params.get("compose") === "topic",
  };
}

export function watchesUrl(loc: Partial<WatchLocation> = {}, open?: string | null): string {
  const p = new URLSearchParams();
  if (loc.view && loc.view !== "new") p.set("view", loc.view);
  if (loc.topic != null) p.set("topic", String(loc.topic));
  if (loc.author) p.set("author", loc.author);
  if (loc.collection != null) p.set("collection", loc.collection);
  if (loc.q) p.set("q", loc.q);
  if (loc.sort && loc.sort !== "found") p.set("sort", loc.sort);
  if (loc.compose) p.set("compose", "topic");
  // A paper to open in the detail pane on arrival, by DOI. The page consumes
  // it and takes it out of the address again.
  if (open) p.set("open", open);
  const q = p.toString();
  return q ? `${WATCHES_PATH}?${q}` : WATCHES_PATH;
}

/** "3 days ago", for when a watch was last looked up. */
export function checkedAgo(at: string | undefined, now = Date.now()): string {
  if (!at) return "Not checked yet";
  const mins = Math.floor((now - new Date(at).getTime()) / 60_000);
  if (mins < 2) return "Checked just now";
  if (mins < 60) return `Checked ${mins} min ago`;
  const hrs = Math.floor(mins / 60);
  if (hrs < 24) return `Checked ${hrs} h ago`;
  const days = Math.floor(hrs / 24);
  return days === 1 ? "Checked yesterday" : `Checked ${days} days ago`;
}

/** "Found today", "Found 3 days ago", for a paper's row. */
export function foundAgo(at: string, now = Date.now()): string {
  const days = Math.floor((now - new Date(at).getTime()) / DAY_MS);
  if (days <= 0) return "Found today";
  if (days === 1) return "Found yesterday";
  if (days < 30) return `Found ${days} days ago`;
  const months = Math.floor(days / 30);
  return months === 1 ? "Found a month ago" : `Found ${months} months ago`;
}
