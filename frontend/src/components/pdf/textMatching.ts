import type { TextItem } from "./types";

/**
 * Compress a string for tolerant matching:
 * - normalize Unicode + ligatures
 * - lowercase
 * - strip whitespace, soft-hyphens, and dashes (handles PDF concat / line-break hyphenation)
 * - strip ALL punctuation except `+` (preserves `C++` vs `C`)
 *
 * Periods are dropped unconditionally: pdf.js frequently emits a
 * sentence-final period as its own text item (`"…information", ".",
 * "Thus far…"`), so an adjacency-conditional keep evaluates differently
 * on the page side (isolated item → dropped) than on the snippet side
 * (attached to the word → kept), and the asymmetry breaks the whole
 * match.
 */
export function compress(s: string): string {
  const norm = s
    .normalize("NFKC")
    .replace(/ﬁ/g, "fi")
    .replace(/ﬂ/g, "fl")
    .toLowerCase();
  const isAlnum = (ch: string) => /[\p{L}\p{N}]/u.test(ch);
  const isStripWs = (ch: string) => /[\s­‐-―−-]/.test(ch);
  // Spacing modifier letters (U+02B0–U+02FF) are Unicode category Lm and
  // would pass the \p{L} check, but extractors disagree on them: poppler
  // renders a math accent as a combining mark glued to its base letter
  // (x̂ → mark silently dropped), while pdf.js emits a standalone ˆ item.
  // Dropping the whole block keeps both sides identical.
  const isModifier = (ch: string) => /[ʰ-˿]/.test(ch);
  let out = "";
  for (let i = 0; i < norm.length; i++) {
    const ch = norm[i];
    if (isStripWs(ch) || isModifier(ch)) continue;
    if (isAlnum(ch)) { out += ch; continue; }
    if (ch === "+") { out += ch; continue; }
    // drop all other punctuation
  }
  return out;
}

interface PageCompressed {
  pageCompressed: string;
  charToItem: number[];
  /** Offset in `pageCompressed` where each item's compressed text begins. */
  itemStart: number[];
}

/** Cache compressed page text per items array — items are stable per page within a doc. */
const pageCompressedCache = new WeakMap<TextItem[], PageCompressed>();

/** Cache match results per (items, snippet+context) so repeated lookups (zoom/resize) are O(1). */
const matchCache = new WeakMap<TextItem[], Map<string, ItemRanges>>();

/**
 * The part of each text item a match covers, as `[start, end)` offsets into the
 * item's raw `str`. Items strictly inside the match cover their whole string.
 */
export type ItemRanges = Map<number, readonly [number, number]>;

interface MatchOptions {
  contextBefore?: string;
  contextAfter?: string;
}

function buildPageCompressed(items: TextItem[]): PageCompressed {
  const cached = pageCompressedCache.get(items);
  if (cached) return cached;
  const charToItem: number[] = [];
  const itemStart: number[] = [];
  let pageCompressed = "";
  for (let idx = 0; idx < items.length; idx++) {
    const c = compress(items[idx].str);
    itemStart.push(pageCompressed.length);
    for (let j = 0; j < c.length; j++) charToItem.push(idx);
    pageCompressed += c;
  }
  const entry = { pageCompressed, charToItem, itemStart };
  pageCompressedCache.set(items, entry);
  return entry;
}

/**
 * Map offsets in an item's compressed text back to its raw string. `start` is
 * the raw index of the character that produces compressed char `from`; `end`
 * is the raw index just past the character that produces compressed char `to - 1`.
 */
function rawSpan(str: string, from: number, to: number): [number, number] {
  // A prefix's compressed length only grows as the prefix does, so each edge
  // is found by binary search: compressing every prefix in turn was
  // quadratic, and one long text run in a crafted PDF froze the tab.
  const firstPrefix = (atLeast: number): number => {
    let lo = 1;
    let hi = str.length;
    let found = -1;
    while (lo <= hi) {
      const mid = (lo + hi) >> 1;
      if (compress(str.slice(0, mid)).length >= atLeast) {
        found = mid;
        hi = mid - 1;
      } else lo = mid + 1;
    }
    return found;
  };
  const end = firstPrefix(to);
  const startPrefix = firstPrefix(from + 1);
  const start = startPrefix === -1 || (end !== -1 && startPrefix > end) ? 0 : startPrefix - 1;
  return [start, end === -1 ? str.length : end];
}

/**
 * Compression drops punctuation, so a match that begins at "(chosen" or ends at
 * "trial)." would otherwise lose the bracket and full stop the reader selected.
 * Grow the raw span over the edge punctuation the snippet itself carries.
 */
function growOverEdgePunctuation(str: string, span: [number, number], snippet: string, grow: { lead: boolean; trail: boolean }) {
  const trimmed = snippet.trim();
  if (grow.lead) {
    const lead = /^[^\p{L}\p{N}\s]+/u.exec(trimmed)?.[0] ?? "";
    for (let k = lead.length - 1; k >= 0 && span[0] > 0 && str[span[0] - 1] === lead[k]; k--) span[0]--;
  }
  if (grow.trail) {
    const trail = /[^\p{L}\p{N}\s]+$/u.exec(trimmed)?.[0] ?? "";
    for (let k = 0; k < trail.length && span[1] < str.length && str[span[1]] === trail[k]; k++) span[1]++;
  }
}

/** Turn a run of compressed page characters into per-item raw ranges. */
function addCompressedRun(
  out: Map<number, [number, number]>,
  items: TextItem[],
  page: PageCompressed,
  from: number,
  to: number,
  snippet: string | null,
) {
  if (to <= from) return;
  const firstItem = page.charToItem[from];
  const lastItem = page.charToItem[to - 1];
  for (let idx = firstItem; idx <= lastItem; idx++) {
    const str = items[idx].str;
    const base = page.itemStart[idx];
    const cLen = (idx + 1 < page.itemStart.length ? page.itemStart[idx + 1] : page.pageCompressed.length) - base;
    if (cLen === 0) {
      // Pure punctuation / whitespace between matched items (a lone ")" or ".").
      out.set(idx, [0, str.length]);
      continue;
    }
    const isFirst = idx === firstItem;
    const isLast = idx === lastItem;
    const span: [number, number] = [0, str.length];
    if (isFirst || isLast) {
      const localFrom = Math.max(0, from - base);
      const localTo = Math.min(cLen, to - base);
      const [rawStart, rawEnd] = rawSpan(str, localFrom, localTo);
      if (isFirst) span[0] = rawStart;
      if (isLast) span[1] = rawEnd;
      if (snippet) growOverEdgePunctuation(str, span, snippet, { lead: isFirst, trail: isLast });
    }
    const prev = out.get(idx);
    if (prev) out.set(idx, [Math.min(prev[0], span[0]), Math.max(prev[1], span[1])]);
    else out.set(idx, span);
  }
}

/**
 * Given the list of text items for a page and the snippet to highlight, return
 * the character range each covered item contributes — exact to the character,
 * so a highlight ends where the reader's selection ended rather than at the
 * edge of the pdf.js text run.
 *
 * If `contextBefore` / `contextAfter` are provided, they are used to disambiguate
 * the Nth occurrence of a snippet that appears multiple times on the page.
 */
export function findMatchingItemRanges(
  items: TextItem[],
  snippet: string,
  options?: MatchOptions,
): ItemRanges {
  const cacheKey = `${snippet} ${options?.contextBefore ?? ""} ${options?.contextAfter ?? ""}`;
  let perItems = matchCache.get(items);
  if (!perItems) { perItems = new Map(); matchCache.set(items, perItems); }
  const cached = perItems.get(cacheKey);
  if (cached) return cached;

  const result = new Map<number, [number, number]>();
  perItems.set(cacheKey, result);

  const snippetCompressed = compress(snippet.trim());
  if (snippetCompressed.length < 3) return result;

  const page = buildPageCompressed(items);
  const { pageCompressed } = page;

  // Context-aware match: prefer the occurrence preceded by contextBefore + followed by contextAfter.
  // Falls back to first occurrence if context is missing or doesn't align.
  let matchStart = -1;
  if (options?.contextBefore || options?.contextAfter) {
    const beforeC = compress((options.contextBefore ?? "").trim());
    const afterC = compress((options.contextAfter ?? "").trim());
    if (beforeC || afterC) {
      const fullStart = pageCompressed.indexOf(beforeC + snippetCompressed + afterC);
      if (fullStart !== -1) matchStart = fullStart + beforeC.length;
    }
  }
  if (matchStart === -1) matchStart = pageCompressed.indexOf(snippetCompressed);

  if (matchStart === -1) {
    // Sentence-level fallback: the snippet as a whole isn't contiguous in
    // the page's item stream (it spans a chunk seam, or contains math that
    // pdf.js orders differently). Highlight the union of its individually
    // locatable sentences instead of nothing.
    const parts = snippet.split(/\n{2,}|(?<=[.!?])\s+/);
    for (const part of parts) {
      const pc = compress(part.trim());
      if (pc.length < 20) continue;
      const at = pageCompressed.indexOf(pc);
      if (at === -1) continue;
      addCompressedRun(result, items, page, at, at + pc.length, part);
    }
    if (result.size === 0) {
      console.debug("[PdfViewer] no match after compression");
      console.debug("[PdfViewer] snippet compressed :", snippetCompressed);
    }
    return result;
  }

  addCompressedRun(result, items, page, matchStart, matchStart + snippetCompressed.length, snippet);
  return result;
}

const indexSetCache = new WeakMap<ItemRanges, Set<number>>();

/** The item indices a snippet touches — for callers that mark whole runs (citation jumps). */
export function findMatchingItemIndices(
  items: TextItem[],
  snippet: string,
  options?: MatchOptions,
): Set<number> {
  const ranges = findMatchingItemRanges(items, snippet, options);
  let indices = indexSetCache.get(ranges);
  if (!indices) { indices = new Set(ranges.keys()); indexSetCache.set(ranges, indices); }
  return indices;
}

/** Find all item indices whose text contains the query (case-insensitive). */
export function findSearchItemIndices(items: TextItem[], query: string): Set<number> {
  const q = query.toLowerCase().trim();
  if (q.length < 2) return new Set();
  const result = new Set<number>();
  for (let i = 0; i < items.length; i++) {
    if (items[i].str.toLowerCase().includes(q)) result.add(i);
  }
  return result;
}


interface ItemGeometry { x: number; y: number; width: number; height: number }

function itemGeometry(item: TextItem): ItemGeometry | null {
  const t = item.transform;
  if (!Array.isArray(t) || t.length < 6) return null;
  const x = Number(t[4]);
  const y = Number(t[5]);
  const width = Number(item.width);
  const height = Math.abs(Number(t[3])) || Math.abs(Number(item.height));
  if (![x, y, width, height].every(Number.isFinite)) return null;
  return { x, y, width, height };
}

/**
 * Rebuild the text a match covers from the text items themselves, putting a
 * space wherever two runs are visibly apart. A browser's selection string only
 * has the spaces pdf.js happened to emit as characters, so justified or tightly
 * kerned lines come out as "thequickbrown". Returns null when the geometry cannot be trusted
 * (or the rebuilt text is not the same letters as the match), so callers keep
 * the selection's own text.
 */
export function textFromItemRanges(items: TextItem[], ranges: ItemRanges): string | null {
  const indices = [...ranges.keys()].sort((a, b) => a - b);
  if (indices.length === 0) return null;
  let out = "";
  let prev: { idx: number; text: string } | null = null;
  for (const idx of indices) {
    const [a, b] = ranges.get(idx)!;
    const piece = items[idx].str.slice(a, b);
    if (piece.length === 0) continue;
    if (prev !== null) {
      const prevItem = items[prev.idx];
      const endsSpace = /\s$/.test(out);
      const startsSpace = /^\s/.test(piece);
      if (!endsSpace && !startsSpace) {
        const g1 = itemGeometry(prevItem);
        const g2 = itemGeometry(items[idx]);
        if (prevItem.hasEOL === true || (g1 && g2 && Math.abs(g1.y - g2.y) > 0.5 * Math.max(g1.height, g2.height))) {
          // A line break: a trailing hyphen followed by a lowercase letter is
          // a word split across lines, anything else is a space.
          if (/[A-Za-z]-$/.test(out) && /^\p{Ll}/u.test(piece)) out = out.slice(0, -1);
          else out += " ";
        } else if (g1 && g2) {
          const gap = g2.x - (g1.x + g1.width);
          if (gap > 0.12 * Math.max(g1.height, g2.height)) out += " ";
        }
      }
    }
    out += piece;
    prev = { idx, text: piece };
  }
  return out.replace(/\s+/g, " ").trim();
}
