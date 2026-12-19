import type { Highlight } from "../../lib/highlights";
import type { ItemRanges } from "./textMatching";
import type { AnnotationDraft } from "./types";

interface PageRendererArgs {
  pageIndex: number;
  highlightMap: Map<number, Set<number>>;
  searchHits: Array<{ pageIdx: number; items: Set<number> }>;
  hitIdx: number;
  searchQuery: string;
  userHighlightMap: Map<number, Map<string, ItemRanges>>;
  userHighlights: Highlight[];
  draft: AnnotationDraft | null;
  /** Current user id (email) — highlights authored by other users render with a `user-hl--shared` modifier. */
  currentUserId?: string | null;
  /** The annotation whose card is pinned open — drawn with a focus ring. */
  activeHighlightId?: string | null;
}

const escapeHtml = (s: string) =>
  s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");

/** `[start, end)` intervals where `query` occurs in `str`, case-insensitively. */
function searchIntervals(str: string, query: string): Array<[number, number]> {
  const q = query.toLowerCase().trim();
  if (!q) return [];
  const lower = str.toLowerCase();
  const out: Array<[number, number]> = [];
  for (let idx = lower.indexOf(q); idx !== -1; idx = lower.indexOf(q, idx + q.length)) out.push([idx, idx + q.length]);
  return out;
}

interface MarkLayer {
  start: number;
  end: number;
  cls: string;
  attrs: string;
  /** Extra class for the piece that ends the layer, when it is cut into several. */
  tailCls?: string;
}

/**
 * Paint `str` with every layer that covers part of it. The string is cut at
 * each layer boundary, and each piece is wrapped in the layers covering it,
 * listed outermost first — so overlapping annotations, a live preview and a
 * search hit can each start and stop mid-word without having to nest cleanly.
 */
function paintSegments(str: string, layers: MarkLayer[], innermost: MarkLayer[]): string {
  const cuts = new Set<number>([0, str.length]);
  for (const l of layers) { cuts.add(l.start); cuts.add(l.end); }
  for (const l of innermost) { cuts.add(l.start); cuts.add(l.end); }
  const points = [...cuts].filter((c) => c >= 0 && c <= str.length).sort((a, b) => a - b);
  let out = "";
  for (let k = 0; k + 1 < points.length; k++) {
    const a = points[k];
    const b = points[k + 1];
    if (a === b) continue;
    let piece = escapeHtml(str.slice(a, b));
    const covers = (l: MarkLayer) => l.start <= a && l.end >= b;
    for (const l of innermost) if (covers(l)) piece = `<mark class="${l.cls}"${l.attrs}>${piece}</mark>`;
    for (let i = layers.length - 1; i >= 0; i--) {
      const l = layers[i];
      if (!covers(l)) continue;
      const cls = l.tailCls && b === l.end ? `${l.cls} ${l.tailCls}` : l.cls;
      piece = `<mark class="${cls}"${l.attrs}>${piece}</mark>`;
    }
    out += piece;
  }
  return out;
}

/** `[start, end)` minus every interval in `holes`. */
function subtract(start: number, end: number, holes: Array<readonly [number, number]>): Array<[number, number]> {
  let parts: Array<[number, number]> = [[start, end]];
  for (const [hs, he] of holes) {
    const next: Array<[number, number]> = [];
    for (const [ps, pe] of parts) {
      if (he <= ps || hs >= pe) { next.push([ps, pe]); continue; }
      if (hs > ps) next.push([ps, hs]);
      if (he < pe) next.push([he, pe]);
    }
    parts = next;
  }
  return parts;
}

/** Build the page renderer (customTextRenderer) for a given page index. */
export function makePageRenderer({
  pageIndex: i,
  highlightMap,
  searchHits,
  hitIdx,
  searchQuery,
  userHighlightMap,
  userHighlights,
  draft,
  currentUserId,
  activeHighlightId,
}: PageRendererArgs): ((props: { str: string; itemIndex: number }) => string) | undefined {
  const pageHighlight = highlightMap.get(i);
  const hasChunkHighlight = pageHighlight && pageHighlight.size > 0;
  const pageSearchHit = searchHits.find((h) => h.pageIdx === i);
  const activeSearchHit = searchHits[hitIdx];
  const isActivePage = activeSearchHit?.pageIdx === i;
  const activeItems = isActivePage ? activeSearchHit.items : undefined;
  const pageUserHighlights = userHighlightMap.get(i);
  const hasUserHighlights = pageUserHighlights && pageUserHighlights.size > 0;
  const pendingPageItems = (draft && draft.pageNumber - 1 === i) ? draft.pendingItems : null;
  const hasPending = pendingPageItems && pendingPageItems.size > 0;
  const hasAnyHighlight = hasChunkHighlight || !!pageSearchHit || hasUserHighlights || !!hasPending;

  if (!hasAnyHighlight) return undefined;

  const userHlsById = new Map<string, Highlight>();
  for (const h of userHighlights) userHlsById.set(h.id, h);
  // The last text run each annotation on this page covers.
  const lastItemOf = new Map<string, number>();
  if (pageUserHighlights) {
    for (const [hlId, ranges] of pageUserHighlights) {
      let last = -1;
      for (const idx of ranges.keys()) if (idx > last) last = idx;
      lastItemOf.set(hlId, last);
    }
  }

  return ({ str, itemIndex }: { str: string; itemIndex: number }) => {
    const isSearchHit = pageSearchHit?.items.has(itemIndex) ?? false;
    const isSearchActive = activeItems?.has(itemIndex) ?? false;
    const isChunk = pageHighlight?.has(itemIndex) ?? false;
    const clamp = (r: readonly [number, number]): [number, number] =>
      [Math.max(0, Math.min(r[0], str.length)), Math.max(0, Math.min(r[1], str.length))];

    // Saved annotations on this item, in store order (outermost first).
    const userRanges: Array<{ hl: Highlight | undefined; id: string; range: [number, number] }> = [];
    if (pageUserHighlights) {
      for (const [hlId, hlRanges] of pageUserHighlights) {
        const r = hlRanges.get(itemIndex);
        if (!r) continue;
        const range = clamp(r);
        if (range[1] > range[0]) userRanges.push({ hl: userHlsById.get(hlId), id: hlId, range });
      }
    }
    const pendingRange = hasPending && draft ? pendingPageItems!.get(itemIndex) : undefined;
    const searching = isSearchHit || isSearchActive;

    // The return value becomes the span's HTML, and the text is the PDF's,
    // which another member may have shared: escape it here too, not only in
    // the marked pieces below.
    if (userRanges.length === 0 && !pendingRange && !searching && !isChunk) return escapeHtml(str);

    const layers: MarkLayer[] = [];
    const saved = userRanges.map((u) => u.range);

    // 1. Chunk (citation-jump) wash, wherever no annotation already paints.
    if (isChunk) {
      const cls = searching ? "chunk-hl chunk-hl--with-search" : "chunk-hl";
      for (const [a, b] of subtract(0, str.length, saved)) layers.push({ start: a, end: b, cls, attrs: "" });
    }

    // 2. Saved annotations, exact to the character.
    userRanges.forEach((u, k) => {
      const overlapping = userRanges.some((o, j) => j !== k && o.range[0] < u.range[1] && o.range[1] > u.range[0]);
      const color = u.hl?.color ?? "amber";
      const style = u.hl?.style ?? "highlight";
      const classes = ["user-hl", `user-hl--${color}`, `user-hl--style-${style}`];
      if (currentUserId && u.hl?.user_id && u.hl.user_id !== currentUserId) classes.push("user-hl--shared");
      if (u.id === activeHighlightId) classes.push("user-hl--active");
      if (overlapping) classes.push("user-hl--overlap");
      // A note is otherwise invisible on the page: flag the end of the mark
      // that carries one, on the last run the annotation covers.
      const noted = !!u.hl?.note?.trim() && lastItemOf.get(u.id) === itemIndex;
      if (k === 0 && searching) classes.push("user-hl--with-search");
      if (k === 0 && isChunk) classes.push("user-hl--with-chunk");
      layers.push({
        start: u.range[0],
        end: u.range[1],
        cls: classes.join(" "),
        attrs: ` data-hl-id="${u.id}" data-hl-style="${style}"`,
        tailCls: noted ? "user-hl--noted" : undefined,
      });
    });

    // 3. Live preview — skipped where a saved annotation already paints, so
    //    re-selecting inside an existing highlight doesn't double the colour.
    //    `data-hl-pending` is what the toolbar re-measures against as the page scrolls.
    if (pendingRange && draft) {
      const cls = `user-hl user-hl--${draft.color} user-hl--style-${draft.style} user-hl--pending`;
      const [ps, pe] = clamp(pendingRange);
      for (const [a, b] of subtract(ps, pe, saved)) layers.push({ start: a, end: b, cls, attrs: ' data-hl-pending="1"' });
    }

    // 4. Search matches sit innermost, so they show through every other layer.
    const searchLayers: MarkLayer[] = searching
      ? searchIntervals(str, searchQuery).map(([a, b]) => ({
          start: a,
          end: b,
          cls: isSearchActive ? "search-hl search-hl--active" : "search-hl",
          attrs: "",
        }))
      : [];

    return paintSegments(str, layers, searchLayers);
  };
}
