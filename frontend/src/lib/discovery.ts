/**
 * Types and pure helpers for paper discovery.
 *
 * Discovery works one collection subtree at a time. A collection is a thematic
 * segment of a library, so "what cites my work?" is a different question for
 * each one, with a different answer: the reader picks a collection first and
 * reads its recommendations second. A parent includes its nested collections,
 * matching the library's scope semantics.
 *
 * What lives in this file is the client's half: the payload shapes, the
 * search/sort the toolbar applies to an already-ranked feed, and how a
 * collection describes itself on the picker. Keeping it pure means all of that
 * is unit-tested without mounting a page.
 */

/**
 * Where a recommendation came from. A feed is the union of its lanes:
 * papers citing the collection, references the collection keeps citing that
 * the reader lacks, papers sharing the collection's references, papers listed
 * as related to it, and new work by authors the reader follows.
 */
export type DiscoveryLane = "cites" | "foundation" | "coupling" | "related" | "author" | "watch";

export const DISCOVERY_LANES: DiscoveryLane[] = ["cites", "foundation", "coupling", "related", "author", "watch"];

/** The lane's name on the Source filter. */
export const LANE_LABELS: Record<DiscoveryLane, string> = {
  cites: "Cites this collection",
  foundation: "Missing foundations",
  coupling: "Shares references",
  related: "Related work",
  author: "Followed authors",
  watch: "Topic watches",
};

/** The short tag a row wears for a lane other than "cites". */
export const LANE_TAGS: Record<DiscoveryLane, string> = {
  cites: "",
  foundation: "Foundation",
  coupling: "Shared refs",
  related: "Related",
  author: "Followed",
  watch: "Watch",
};

/** A paper in the chosen collection that a discovered paper is tied to. */
export interface DiscoverySeed {
  doc_id: string;
  title: string;
  /** The library paper's own citation count, when looked up. */
  citations?: number;
}

/** One recommended paper, always relative to the collection being explored. */
export interface DiscoveryItem {
  doi: string;
  title: string;
  authors: string;
  pub_year: string;
  /** The year its sources gave when that is still ahead (a journal issue not
   *  out yet); `pub_year` then holds the current year. */
  issue_year?: string;
  venue: string;

  seeds: DiscoverySeed[];
  /** How many of the collection's papers this one is tied to (seeds). */
  overlap: number;
  /** The lane that brought it in, and every lane that found it. Absent
   *  means "cites". */
  lane?: DiscoveryLane;
  lanes?: DiscoveryLane[];
  /** The lane's own measure: references shared for "coupling", else overlap. */
  strength?: number;
  /** Followed authors who wrote it ("author" lane). */
  followed_authors?: string[];
  /** The queries of the topic watches it matched ("watch" lane). */
  watches?: string[];
  seed_read_later: boolean;
  seed_opened: boolean;
  newest_seed_at: string;

  score: number;
  /** Short factual labels explaining the ranking, always present. */
  signals: string[];

  /** The model's one-line case for the paper; absent when it wasn't picked. */
  reason?: string;
  /** The model's own 0-100 rating, -1 when it did not rate this paper. */
  llm_relevance: number;

  /** The paper's own global citation count (OpenAlex), -1 when unknown. */
  cited_by: number;
  /** cited_by spread over the paper's age, -1 when unknown. */
  citations_per_year: number;
  /** OpenAlex source type of the venue: "journal", "conference", "repository", … */
  venue_type: string;
  peer_reviewed: boolean;
  preprint: boolean;
  /** Why the venue counted: one the reader follows, or one this collection's papers share. */
  venue_match?: "followed" | "collection";
  /** Discovery first learnt of this paper after the reader's previous visit. */
  is_new?: boolean;
  /** Best cosine against the collection's centres, -1 (or absent) when the
   *  paper has no vector yet. */
  similarity?: number;
  /** Where that similarity sits in this feed, 0–1 (0.9: closer than 90% of
   *  its papers), -1 when unknown. */
  similarity_rank?: number;
}

/**
 * One collection on the picker. It carries enough to explain a collection
 * that would come back empty: whether its papers have no citers or have not
 * been looked up yet.
 */
export interface DiscoveryCollection {
  name: string;
  /** Papers in the collection and all nested collections. */
  documents: number;
  /** How many of them have citation data cached yet. */
  with_citations: number;
  /** Distinct papers citing the collection that aren't in the library. */
  candidates: number;
  /** When the collection last gained a paper. */
  updated_at: string;
  /** Roughly how many papers the other lanes offer it. */
  other_candidates?: number;
}

const COLLECTION_SEPARATOR = "/";

/** The collection's own name, without its ancestors. */
export function collectionOwnLabel(path: string): string {
  if (!path) return "Unfiled papers";
  const at = path.lastIndexOf(COLLECTION_SEPARATOR);
  return at === -1 ? path : path.slice(at + 1);
}

/** How many ancestor levels a collection has. */
export function collectionDepth(path: string): number {
  return path ? path.split(COLLECTION_SEPARATOR).length - 1 : 0;
}

/** The immediate parent path, or the empty string for a root collection. */
export function collectionParentPath(path: string): string {
  const at = path.lastIndexOf(COLLECTION_SEPARATOR);
  return at === -1 ? "" : path.slice(0, at);
}

/** Whether the picker has a direct child row below this collection. */
export function collectionHasChildren(collections: DiscoveryCollection[], path: string): boolean {
  return collections.some((c) => collectionParentPath(c.name) === path);
}

export interface DiscoveryResponse {
  /** The collection this feed belongs to. */
  collection: DiscoveryCollection;
  items: DiscoveryItem[];
  total_candidates: number;
  /** How many papers the reader has already answered for in this collection. */
  handled: number;
  ranked: boolean;
  model?: string;
  ranked_at?: string;
  /**
   * A ranking pass for this collection is queued or running on the server.
   * Ranking is a background job, not something a page load waits for, so this
   * is what tells the page to check back rather than conclude the collection
   * simply has no reasons to show.
   */
  ranking_pending?: boolean;
  ranking_error?: string;
  /** Set while the model's ranking waits for AI credits
   *  ("ai_credits_exhausted"): the feed is in its own order, or the last
   *  ranking made, and ranking_note says so. */
  ranking_paused?: string;
  ranking_note?: string;
  /** How many items are marked is_new. */
  new_count?: number;
  /** The visit "new" is measured from; absent on a first visit. */
  previous_visit_at?: string;
}

/**
 * A reader's answer to one recommendation.
 *
 * A feed that cannot take an answer is a feed that never moves: the same rows
 * hold the top of it every visit. Both answers remove the paper from this
 * collection: "hidden" because it was not worth the reader's time, "saved"
 * because it is already on its way into the library and does not need to be
 * recommended again while the import runs.
 */
export type DiscoveryVerdict = "hidden" | "saved";

/** One answered-for paper, as the undo list shows it back. */
export interface DiscoveryHandledItem {
  doi: string;
  title: string;
  state: DiscoveryVerdict;
  at: string;
}

const emptyCollection: DiscoveryCollection = {
  name: "",
  documents: 0,
  with_citations: 0,
  candidates: 0,
  updated_at: "",
};

export const emptyDiscovery: DiscoveryResponse = {
  collection: emptyCollection,
  items: [],
  total_candidates: 0,
  handled: 0,
  ranked: false,
};

export type DiscoverySort = "relevance" | "similar" | "overlap" | "cited" | "year" | "title";

export const DISCOVERY_SORT_LABELS: Record<DiscoverySort, string> = {
  relevance: "Best match",
  similar: "Most similar",
  overlap: "Most overlap",
  cited: "Most cited",
  year: "Newest first",
  title: "Title A–Z",
};

export interface DiscoveryFilters {
  query: string;
  /** Keep only papers the model picked and explained. */
  recommendedOnly: boolean;
  /** Keep only papers that arrived since the reader's previous visit. */
  newOnly: boolean;
  /** Keep only papers found by one of these lanes; empty keeps all. */
  lanes: DiscoveryLane[];
}

export const noDiscoveryFilters: DiscoveryFilters = {
  query: "",
  recommendedOnly: false,
  newOnly: false,
  lanes: [],
};

/** True when any filter would narrow the feed. */
export function hasActiveFilters(f: DiscoveryFilters): boolean {
  return f.query.trim() !== "" || f.recommendedOnly || f.newOnly || f.lanes.length > 0;
}

/** The lane a row is labelled with ("cites" for payloads without one). */
export function itemLane(item: DiscoveryItem): DiscoveryLane {
  return item.lane ?? "cites";
}

/** Every lane that found a paper. */
export function itemLanes(item: DiscoveryItem): DiscoveryLane[] {
  return item.lanes && item.lanes.length > 0 ? item.lanes : [itemLane(item)];
}

/** How a row is tied to the collection, in a sentence: the overlap column's
 *  tooltip and the detail pane's heading for its seeds. */
export function laneTieText(item: DiscoveryItem): string {
  const n = item.overlap;
  const papers = `${n} paper${n === 1 ? "" : "s"}`;
  switch (itemLane(item)) {
    case "foundation":
      return `Cited by ${papers} in this collection`;
    case "coupling": {
      const refs = item.strength ?? n;
      return `Shares ${refs} reference${refs === 1 ? "" : "s"} with ${papers} in this collection`;
    }
    case "related":
      return `Related to ${papers} in this collection`;
    case "author":
      return n > 0 ? `Same author as ${papers} in this collection` : "By an author you follow";
    case "watch":
      return `Matches your topic watch ${watchQueries(item)}`;
    default:
      return `Cites ${papers} in this collection`;
  }
}

/** The label above a row's seeds in the detail pane. */
export function laneSeedHeading(item: DiscoveryItem): string {
  switch (itemLane(item)) {
    case "foundation":
      return "Cited by";
    case "coupling":
      return "Shares references with";
    case "related":
      return "Related to";
    case "author":
      return "Same author as";
    case "watch":
      return "Watched for";
    default:
      return "Builds on";
  }
}

/** A row's watch queries, quoted, for its tie text. */
function watchQueries(item: DiscoveryItem): string {
  const qs = item.watches ?? [];
  if (qs.length === 0) return "";
  const shown = qs.slice(0, 2).map((q) => `“${q}”`).join(", ");
  return qs.length > 2 ? `${shown} and ${qs.length - 2} more` : shown;
}

/** A row's similarity, -1 when unknown. */
function itemSimilarity(item: DiscoveryItem): number {
  return typeof item.similarity === "number" && item.similarity >= 0 ? item.similarity : -1;
}

/** Whether any row in a feed carries a similarity: the "Most similar" sort
 *  and the detail pane's meter only mean something then. */
export function feedHasSimilarity(items: DiscoveryItem[]): boolean {
  return items.some((it) => itemSimilarity(it) >= 0);
}

/**
 * How close a paper is to its collection's subject, for the detail pane's
 * meter: a 0–1 position within this feed and a phrase for it. Null when the
 * paper has no vector or the feed has too few for a position.
 */
export function similarityMeter(item: DiscoveryItem): { value: number; label: string } | null {
  const r = item.similarity_rank;
  if (typeof r !== "number" || r < 0 || itemSimilarity(item) < 0) return null;
  const value = Math.min(1, Math.max(0, r));
  const pct = Math.round(value * 100);
  let label: string;
  if (value >= 0.8) label = `Very close to this collection's subject (closer than ${pct}% of this feed)`;
  else if (value >= 0.5) label = `Close to this collection's subject (closer than ${pct}% of this feed)`;
  else if (value >= 0.2) label = `Somewhat related to this collection's subject (closer than ${pct}% of this feed)`;
  else label = "Further from this collection's subject than most of this feed";
  return { value, label };
}

/** Free-text match across the fields shown on a row, plus the model's reason. */
function itemMatchesQuery(item: DiscoveryItem, query: string): boolean {
  const q = query.trim().toLowerCase();
  if (!q) return true;
  const haystack = [
    item.title,
    item.authors,
    item.venue,
    item.reason ?? "",
    ...item.seeds.map((s) => s.title),
    ...(item.watches ?? []),
  ];
  return haystack.some((s) => s.toLowerCase().includes(q));
}

export function filterDiscoveries(items: DiscoveryItem[], f: DiscoveryFilters): DiscoveryItem[] {
  return items.filter((it) => {
    if (f.recommendedOnly && !it.reason) return false;
    if (f.newOnly && !it.is_new) return false;
    if (f.lanes.length > 0 && !itemLanes(it).some((l) => f.lanes.includes(l))) return false;
    return itemMatchesQuery(it, f.query);
  });
}

/**
 * Sorting is stable and never mutates the input. "relevance" preserves the
 * server's ranking, which already blends the citation signals with the model's
 * judgement; re-sorting it client-side would throw that away.
 */
export function sortDiscoveries(items: DiscoveryItem[], mode: DiscoverySort): DiscoveryItem[] {
  const copy = [...items];
  switch (mode) {
    case "overlap":
      return copy.sort((a, b) => b.overlap - a.overlap || b.score - a.score);
    case "similar":
      // Papers without a vector yet (-1) sink below every known one.
      return copy.sort((a, b) => itemSimilarity(b) - itemSimilarity(a) || b.score - a.score);
    case "cited":
      // Unknown counts (-1) sink below every known one, including a real 0.
      return copy.sort((a, b) => (b.cited_by ?? -1) - (a.cited_by ?? -1) || b.score - a.score);
    case "year":
      return copy.sort(
        (a, b) => (parseInt(b.pub_year, 10) || 0) - (parseInt(a.pub_year, 10) || 0) || b.score - a.score
      );
    case "title":
      return copy.sort((a, b) => (a.title || "").localeCompare(b.title || ""));
    case "relevance":
    default:
      return copy;
  }
}

/**
 * Take one paper off a feed, as answering it does.
 *
 * The count of what has been answered for moves with it, so the toolbar's
 * "Handled" number is right the instant the row goes rather than a round trip
 * later. The server's own count replaces it as soon as the write comes back.
 */
export function withoutPaper(resp: DiscoveryResponse, doi: string): DiscoveryResponse {
  const key = doi.toLowerCase();
  const items = resp.items.filter((it) => it.doi.toLowerCase() !== key);
  if (items.length === resp.items.length) return resp;
  return { ...resp, items, handled: resp.handled + 1 };
}

/**
 * Put a paper back where it was taken from.
 *
 * Splicing at the old index is what makes undo read as undo: the paper
 * reappears where the reader's eye left it, rather than at the top of a list
 * it never led. Putting back a paper that is already there is a no-op, so a
 * double undo cannot duplicate a row.
 */
export function restorePaper(
  resp: DiscoveryResponse,
  item: DiscoveryItem,
  at: number
): DiscoveryResponse {
  const key = item.doi.toLowerCase();
  if (resp.items.some((it) => it.doi.toLowerCase() === key)) return resp;
  const items = [...resp.items];
  items.splice(Math.min(Math.max(at, 0), items.length), 0, item);
  return { ...resp, items, handled: Math.max(0, resp.handled - 1) };
}

/**
 * What a collection can offer right now. The picker shows every collection
 * whatever its state, so "discovery found nothing for these papers" is never
 * mistaken for "discovery does not know about these papers".
 */
type CollectionState = "ready" | "waiting" | "none" | "empty";

export function collectionState(c: DiscoveryCollection): CollectionState {
  if (c.documents === 0) return "empty";
  if (c.candidates > 0 || (c.other_candidates ?? 0) > 0) return "ready";
  if (c.with_citations === 0) return "waiting";
  return "none";
}

/** Whether opening this collection would show anything. */
export function isExplorable(c: DiscoveryCollection): boolean {
  return collectionState(c) === "ready";
}

/** The headline a card leads with: what is waiting inside. */
export function collectionHeadline(c: DiscoveryCollection): string {
  switch (collectionState(c)) {
    case "ready":
      // Both the noun and the verb move: "1 paper cites this", "9 papers cite
      // this". A collection only the other lanes have found for leads with
      // those instead.
      if (c.candidates === 0) {
        const n = c.other_candidates ?? 0;
        return n === 1 ? "1 related paper" : `${n.toLocaleString()} related papers`;
      }
      return c.candidates === 1
        ? "1 paper cites this"
        : `${c.candidates.toLocaleString()} papers cite this`;
    case "waiting":
      return "Looking up citations";
    case "none":
      return "Nothing new";
    case "empty":
    default:
      return "No papers yet";
  }
}

/** The line under the headline, explaining where that number came from. */
export function collectionHint(c: DiscoveryCollection, hasChildren = false): string {
  const papers = `${c.documents} paper${c.documents === 1 ? "" : "s"}`;
  const subtreeScope = hasChildren ? " in this collection and its sub-collections" : "";
  switch (collectionState(c)) {
    case "ready": {
      // The row already leads with the candidate count; a provenance sentence
      // here would compete with the hierarchy for attention.
      const other = c.other_candidates ?? 0;
      return c.candidates > 0 && other > 0
        ? `and ${other.toLocaleString()} more related to it`
        : "";
    }
    case "waiting":
      return `Citation data for these ${papers}${subtreeScope} arrives a few minutes after upload`;
    case "none":
      return `Everything citing these ${papers}${subtreeScope} is already in your library`;
    case "empty":
    default:
      return "Add papers here and discovery will track what cites them";
  }
}

/**
 * The number beside a collection in Discovery's sidebar: the same thing its
 * headline counts. Papers citing it, or, when nothing does yet, the related
 * papers the other lanes found, so a collection with a feed never shows an
 * empty count.
 */
export function collectionCount(c: DiscoveryCollection): number {
  return c.candidates > 0 ? c.candidates : c.other_candidates ?? 0;
}

/** The sidebar row's tooltip: what its number counts, or why there is none. */
export function collectionRowTitle(c: DiscoveryCollection, hasChildren = false): string {
  const name = collectionLabel(c.name);
  if (collectionState(c) === "ready" && c.candidates > 0) {
    const n = c.candidates;
    return `${name}: ${n.toLocaleString()} paper${n === 1 ? "" : "s"} outside your library cite${n === 1 ? "s" : ""} it. Its feed shows the ones most closely tied to it.`;
  }
  const hint = collectionHint(c, hasChildren);
  return `${name}: ${collectionHeadline(c)}${hint ? `. ${hint[0].toUpperCase()}${hint.slice(1)}` : ""}.`;
}

/**
 * Library collections Discovery has no row for: it lists a collection through
 * the papers filed in it, so one with no papers yet would otherwise vanish
 * from its sidebar while the library's lists it. Archived collections stay
 * out, as they do in discovery.
 */
export function collectionsWithoutDiscovery(
  libraryPaths: readonly string[],
  collections: readonly DiscoveryCollection[],
  archived: ReadonlySet<string> = new Set(),
): string[] {
  const known = new Set(collections.map((c) => c.name));
  return libraryPaths.filter((p) => p !== "" && !known.has(p) && !archived.has(p));
}

/**
 * The count on a feed's scope line. "12 of 120" read as a contradiction of
 * the sidebar's number; each figure now says what it counts.
 */
export function feedCountLabel(shown: number, total: number, picksOnly: boolean): string {
  if (total === 0) return "No new papers";
  if (shown === total) return `${total.toLocaleString()} paper${total === 1 ? "" : "s"}`;
  return picksOnly
    ? `${shown.toLocaleString()} top pick${shown === 1 ? "" : "s"} · ${(total - shown).toLocaleString()} more`
    : `${shown.toLocaleString()} of ${total.toLocaleString()}`;
}

/**
 * How the feed relates to the sidebar's count for the collection: the
 * sidebar counts every paper citing it; the feed keeps the closest of them
 * (and related work). Empty when the feed holds the whole pool.
 */
export function feedPoolTitle(total: number, pool: number): string {
  if (pool <= total) return "";
  return `${pool.toLocaleString()} papers outside your library cite this collection (the number beside it in the sidebar). The feed keeps the ${total.toLocaleString()} most closely tied to it; top picks are the ones the assistant singled out.`;
}

/**
 * Picker order follows the collection tree. Keeping each parent immediately
 * before its descendants makes the indentation and branch guides readable;
 * sorting by readiness first would scatter a subtree across the page.
 */
export function sortCollections(collections: DiscoveryCollection[]): DiscoveryCollection[] {
  return [...collections].sort((a, b) => {
    const left = a.name.split(COLLECTION_SEPARATOR);
    const right = b.name.split(COLLECTION_SEPARATOR);
    for (let i = 0; i < Math.min(left.length, right.length); i++) {
      const order = left[i].localeCompare(right[i]);
      if (order !== 0) return order;
    }
    return left.length - right.length;
  });
}

/** Human label for a collection; unfiled papers get a name of their own. */
export function collectionLabel(name: string): string {
  return name === "" ? "Unfiled papers" : name;
}

/** 1234 → "1.2k", 56789 → "57k": the column is narrow and the exact figure is
 *  in the cell's title. */
export function compactCount(n: number): string {
  if (n < 1000) return String(n);
  if (n < 10000) return `${(Math.floor(n / 100) / 10).toString()}k`;
  if (n < 1000000) return `${Math.floor(n / 1000)}k`;
  return `${(Math.floor(n / 100000) / 10).toString()}M`;
}

/**
 * The discovery map with one library paper picked out on it: selected, so it
 * is ringed and labelled, its citation links are drawn and its card is open.
 * Library papers are on the map under their document id. The map is desktop
 * only, so this is only offered there.
 */
export function discoveryMapUrl(docId: string): string {
  return `/library/citations?paper=${encodeURIComponent(docId)}`;
}
