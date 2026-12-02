/**
 * The citation map's filters, and the map's state as a thing that can be put
 * in a link.
 *
 * A filter on this map never removes a paper. It greys the ones that do not
 * match and leaves them where they were, because a map with papers taken out
 * of it is a different map: the layout re-runs, everything moves, and the
 * reader loses the picture they were narrowing. What they asked was "which of
 * these", and the answer to that is the same picture with fewer lights on.
 *
 * The two switches that *do* take papers off the canvas — the citing cloud,
 * and the references the library leans on — are a different kind of control.
 * They do not narrow the map, they change what it is a map of, and even they
 * leave the hidden papers in the layout so that turning one back on does not
 * rearrange the rest.
 *
 * Filters are about the outside papers. The reader's own are the frame the
 * map is drawn against: asking for preprints, or for papers citing three of
 * theirs, is a question about the cloud, and greying half the library in
 * answer would be reading the question wrong. Year is the exception, because
 * "what was happening between 2019 and 2021" is a question about all of it.
 */

import type { MapLayout } from "./graphLayout";
import { yearOf, type GraphNode, type PaperStatus, type SizeBy } from "./paperGraph";

/** A paper's publication status as the filter sees it; "unknown" is a real one. */
export type StatusKey = PaperStatus | "unknown";

export const STATUS_KEYS: StatusKey[] = ["published", "preprint", "unknown"];

export const STATUS_LABELS: Record<StatusKey, string> = {
  published: "Peer-reviewed",
  preprint: "Preprints",
  unknown: "Unknown",
};

export interface MapFilters {
  /** The statuses to keep lit. Empty keeps all of them. */
  status: StatusKey[];
  yearFrom: number | null;
  yearTo: number | null;
  /** An outside paper must be tied to at least this many of the reader's. 1 is off. */
  minReach: number;
  /** An outside paper must itself be cited at least this often. 0 is off. */
  minCitations: number;
  /** Take the citing cloud off the canvas. */
  hideCiters: boolean;
  /** Take the references the library leans on off the canvas. */
  hideFoundations: boolean;
}

export const noMapFilters: MapFilters = {
  status: [],
  yearFrom: null,
  yearTo: null,
  minReach: 1,
  minCitations: 0,
  hideCiters: false,
  hideFoundations: false,
};

export function statusOf(node: Pick<GraphNode, "status">): StatusKey {
  return node.status ?? "unknown";
}

/** How many of the reader's papers an outside paper is tied to, either way round. */
export function tiesOf(node: Pick<GraphNode, "kind" | "reach" | "drawn">): number {
  return node.kind === "foundation" ? node.drawn : node.reach;
}

/** Whether any filter is greying anything. The two kind switches do not count. */
export function isNarrowing(f: MapFilters): boolean {
  return f.status.length > 0 || f.yearFrom !== null || f.yearTo !== null || f.minReach > 1 || f.minCitations > 0;
}

/** How many controls are away from their resting state, for the button's badge. */
export function activeFilterCount(f: MapFilters): number {
  return Number(f.status.length > 0)
    + Number(f.yearFrom !== null || f.yearTo !== null)
    + Number(f.minReach > 1)
    + Number(f.minCitations > 0)
    + Number(f.hideCiters)
    + Number(f.hideFoundations);
}

/**
 * Whether a paper stays lit under the filters.
 *
 * A paper the filter cannot place fails it: with a year range set, a paper
 * with no year is greyed, and with a citation floor set, so is one that has
 * never been looked up. The alternative — letting unknowns through — makes
 * every filter leak, and a reader who asked for 2020 onwards and sees undated
 * papers lit has no way to tell them from the ones that qualified.
 */
export function passesFilters(node: GraphNode, f: MapFilters): boolean {
  if (f.yearFrom !== null || f.yearTo !== null) {
    const y = yearOf(node);
    if (y === null) return false;
    if (f.yearFrom !== null && y < f.yearFrom) return false;
    if (f.yearTo !== null && y > f.yearTo) return false;
  }
  if (node.in_library) return true;
  if (f.status.length > 0 && !f.status.includes(statusOf(node))) return false;
  if (f.minReach > 1 && tiesOf(node) < f.minReach) return false;
  if (f.minCitations > 0 && (node.citations ?? -1) < f.minCitations) return false;
  return true;
}

/** Whether a paper is taken off the canvas by one of the two kind switches. */
export function isHiddenKind(node: Pick<GraphNode, "kind">, f: MapFilters): boolean {
  return (node.kind === "citer" && f.hideCiters) || (node.kind === "foundation" && f.hideFoundations);
}

/** What the filter controls need to know about a map to draw themselves. */
export interface FilterBounds {
  /** Earliest and latest year on the map, or null when no paper has one. */
  years: [number, number] | null;
  /** The most of the reader's papers any outside paper is tied to. */
  maxReach: number;
  /** Outside papers per status, for the counts on the status switches. */
  status: Record<StatusKey, number>;
  /** Whether any outside paper's citation count is known at all. */
  hasCitations: boolean;
  citers: number;
  foundations: number;
}

/** The earliest year the slider offers: one stray classic must not own the track. */
const YEAR_SPAN = 40;

export function filterBounds(nodes: GraphNode[]): FilterBounds {
  let min = Infinity;
  let max = -Infinity;
  const out: FilterBounds = {
    years: null,
    maxReach: 1,
    status: { published: 0, preprint: 0, unknown: 0 },
    hasCitations: false,
    citers: 0,
    foundations: 0,
  };
  for (const n of nodes) {
    const y = yearOf(n);
    if (y !== null) {
      if (y < min) min = y;
      if (y > max) max = y;
    }
    if (n.in_library) continue;
    out.status[statusOf(n)]++;
    out.maxReach = Math.max(out.maxReach, tiesOf(n));
    if (n.citations != null) out.hasCitations = true;
    if (n.kind === "foundation") out.foundations++;
    else out.citers++;
  }
  if (max >= min) out.years = [Math.max(min, max - YEAR_SPAN), max];
  return out;
}

/** The floors the citation filter offers. A slider over 0–50,000 is unusable. */
export const CITATION_FLOORS = [0, 10, 50, 100, 500, 1000];

// ── The map as a link ───────────────────────────────────────────────

/**
 * Everything about the map a reader set and would expect a link to keep.
 *
 * The single selected paper is not here: it belongs to the surface, which
 * already had a parameter for it before the map had any state of its own.
 */
export interface MapState {
  layout: MapLayout;
  sizeBy: SizeBy;
  filters: MapFilters;
  /** Several papers selected together, by node id. */
  group: string[];
}

export const restingMapState: MapState = {
  layout: "organic",
  sizeBy: "reach",
  filters: noMapFilters,
  group: [],
};

/** The parameters the map owns. Anything else in the query string is not its to touch. */
export const MAP_PARAMS = ["layout", "size", "status", "years", "reach", "cited", "hide", "sel"] as const;

/**
 * The map's state as query parameters. Only what is away from rest is
 * written, so a map nobody has touched has a clean address.
 */
export function encodeMapState(state: MapState): [string, string][] {
  const out: [string, string][] = [];
  const f = state.filters;
  if (state.layout !== "organic") out.push(["layout", state.layout]);
  if (state.sizeBy !== "reach") out.push(["size", state.sizeBy]);
  if (f.status.length > 0) out.push(["status", f.status.join(",")]);
  if (f.yearFrom !== null || f.yearTo !== null) out.push(["years", `${f.yearFrom ?? ""}-${f.yearTo ?? ""}`]);
  if (f.minReach > 1) out.push(["reach", String(f.minReach)]);
  if (f.minCitations > 0) out.push(["cited", String(f.minCitations)]);
  const hide = [f.hideCiters && "citers", f.hideFoundations && "foundations"].filter(Boolean);
  if (hide.length > 0) out.push(["hide", hide.join(",")]);
  // One parameter each: a DOI may contain any separator one could pick.
  for (const id of state.group) out.push(["sel", id]);
  return out;
}

function wholeNumber(raw: string | null, min: number, max: number): number | null {
  if (!raw || !/^\d+$/.test(raw)) return null;
  const n = parseInt(raw, 10);
  return n >= min && n <= max ? n : null;
}

/**
 * Read a map's state back out of a query string.
 *
 * A link is typed, pasted, truncated by a chat client and edited by hand, so
 * every field is read defensively and anything unrecognised is dropped rather
 * than trusted: a bad parameter costs the reader that one setting, not the
 * page.
 */
export function decodeMapState(params: URLSearchParams): MapState {
  const layout = params.get("layout");
  const size = params.get("size");
  const years = /^(\d{4})?-(\d{4})?$/.exec(params.get("years") ?? "");
  const hide = (params.get("hide") ?? "").split(",");
  const status = (params.get("status") ?? "")
    .split(",")
    .filter((s): s is StatusKey => (STATUS_KEYS as string[]).includes(s));
  return {
    layout: layout === "timeline" || layout === "collections" ? layout : "organic",
    sizeBy: size === "citations" ? "citations" : "reach",
    filters: {
      status: [...new Set(status)],
      yearFrom: years?.[1] ? parseInt(years[1], 10) : null,
      yearTo: years?.[2] ? parseInt(years[2], 10) : null,
      minReach: wholeNumber(params.get("reach"), 2, 999) ?? 1,
      minCitations: wholeNumber(params.get("cited"), 1, 10_000_000) ?? 0,
      hideCiters: hide.includes("citers"),
      hideFoundations: hide.includes("foundations"),
    },
    group: [...new Set(params.getAll("sel").filter(Boolean))].slice(0, 200),
  };
}

/** Whether two states would write the same link. */
export function sameMapState(a: MapState, b: MapState): boolean {
  return JSON.stringify(encodeMapState(a)) === JSON.stringify(encodeMapState(b));
}
