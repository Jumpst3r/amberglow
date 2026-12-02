import type { TextItem } from "./types";

/**
 * Column geometry for the phone reader.
 *
 * A phone fits a Letter-width page into ~390px, which draws a 9pt body face at
 * roughly 5.5px — legible only as a shape. The page is the wrong unit on that
 * screen: an academic paper is typeset in columns, and one column of a
 * two-column paper is about 257pt wide, which fits a phone at a comfortable
 * reading size. So when the reader is sent to a passage (a citation opened from
 * an answer) or asks for a closer look (a double-tap), the viewer zooms the
 * *column* that passage sits in to the width of the screen rather than the page.
 *
 * Everything here works in PDF user-space units and is pure, so the geometry can
 * be tested without a document: the caller converts to CSS pixels with the scale
 * its surface happens to be drawing at.
 */

/** A text run's box on the page, in PDF units with the origin at the page's top-left. */
export interface TextSpanBox {
  x0: number;
  x1: number;
  /** Distance from the top of the page to the top of the run. */
  top: number;
  height: number;
}

/** Left and right edge of a text column, in PDF units. */
export interface ColumnBounds {
  left: number;
  right: number;
}

/** Bins the page is divided into when looking for the gutters between columns. */
const BINS = 160;

/**
 * A run wider than this share of the page spans the measure rather than sitting
 * in a column: a title, the authors, a `figure*` caption, a display equation set
 * across both columns. Such runs cross the gutter, so counting them is what
 * makes a gutter look busy — they are left out of the profile the gutters are
 * read from, and the columns either side of them are found regardless.
 */
const SPANNING_RATIO = 0.55;

/**
 * Share of the busiest bin at or below which a bin reads as whitespace. With the
 * spanning runs already excluded a real gutter is empty, so this only has to
 * absorb the odd wide-ish run that crosses it — a bin carrying a twentieth of a
 * column's lines is still whitespace.
 */
const QUIET_RATIO = 0.05;

/** Narrowest whitespace, in bins, that reads as a gutter rather than a word space. */
const MIN_GUTTER_BINS = 2;

/** Below this peak the profile carries too few lines to say where a gutter is. */
const MIN_PROFILE_PEAK = 4;

/** Text runs a page needs before its geometry is worth reading at all. */
const MIN_TEXT_RUNS = 8;

/** A run narrower than this share of the page is noise, not a column. */
const MIN_COLUMN_RATIO = 0.15;

/**
 * Box for one pdf.js text item, or null when the item carries no usable
 * geometry (an empty run, or a transform pdf.js could not resolve).
 */
export function spanBox(item: TextItem, pageHeight: number): TextSpanBox | null {
  const transform = item.transform;
  if (!Array.isArray(transform) || transform.length < 6) return null;
  const x = Number(transform[4]);
  const baseline = Number(transform[5]);
  const width = Number(item.width);
  if (!Number.isFinite(x) || !Number.isFinite(baseline) || !Number.isFinite(width) || width <= 0) return null;
  if (typeof item.str !== "string" || item.str.trim().length === 0) return null;
  const rawHeight = Number(item.height);
  // Vertical scale of the text matrix is the fallback when pdf.js reports no
  // height — a zero-height box would place the scroll target on the baseline.
  const height = Number.isFinite(rawHeight) && rawHeight > 0 ? rawHeight : Math.abs(Number(transform[3])) || 10;
  return { x0: x, x1: x + width, top: pageHeight - baseline - height, height };
}

/** Boxes for a page's text items, aligned with the item indices (null where unusable). */
export function spanBoxes(items: TextItem[], pageHeight: number): Array<TextSpanBox | null> {
  return items.map((item) => spanBox(item, pageHeight));
}

/** Union of the boxes at the given item indices — the passage being focused. */
export function boundsOfItems(
  boxes: Array<TextSpanBox | null>,
  indices: Iterable<number>,
): { x0: number; x1: number; top: number; bottom: number } | null {
  let x0 = Infinity;
  let x1 = -Infinity;
  let top = Infinity;
  let bottom = -Infinity;
  let found = false;
  for (const index of indices) {
    const box = boxes[index];
    if (!box) continue;
    found = true;
    x0 = Math.min(x0, box.x0);
    x1 = Math.max(x1, box.x1);
    top = Math.min(top, box.top);
    bottom = Math.max(bottom, box.top + box.height);
  }
  return found ? { x0, x1, top, bottom } : null;
}

/**
 * The columns of a page, as bin ranges, read from the whitespace between them.
 *
 * Every run that sits inside the measure adds one to each bin it covers, so the
 * profile across the page is a plateau per column with an empty trough between
 * them. The troughs wide enough to be a gutter — and with type on both sides, so
 * the outer margins don't count — are what cut the page into columns.
 *
 * Spanning runs are already out of the profile, so a title, a full-width figure
 * caption or a two-column-wide equation leaves the gutter under it empty.
 */
function columnBins(coverage: number[]): Array<{ from: number; to: number }> {
  const peak = Math.max(...coverage);
  // Nothing in the measure — a single-column page, whose lines are all spanning
  // runs by this page's standard. One band, the whole page, is the right answer.
  if (peak < MIN_PROFILE_PEAK) return [{ from: 0, to: BINS - 1 }];

  const quiet = peak * QUIET_RATIO;
  const hasText = coverage.map((count) => count > quiet);
  const bands: Array<{ from: number; to: number }> = [];
  let bandStart = 0;
  for (let bin = 0; bin < BINS; ) {
    if (hasText[bin]) { bin++; continue; }
    let end = bin;
    while (end + 1 < BINS && !hasText[end + 1]) end++;
    const wideEnough = end - bin + 1 >= MIN_GUTTER_BINS;
    const textBefore = hasText.slice(0, bin).some(Boolean);
    const textAfter = hasText.slice(end + 1).some(Boolean);
    if (wideEnough && textBefore && textAfter) {
      if (bandStart <= bin - 1) bands.push({ from: bandStart, to: bin - 1 });
      bandStart = end + 1;
    }
    bin = end + 1;
  }
  if (bandStart <= BINS - 1) bands.push({ from: bandStart, to: BINS - 1 });
  return bands;
}

/**
 * The column holding `targetX`, or the nearest one when the target is in a
 * gutter or a margin — a double-tap between the columns still means "closer".
 *
 * Returns null when the page carries too little text to tell, or when the column
 * found is too narrow to be one (page numbers down the outer edge).
 */
export function detectColumnBounds(
  boxes: Array<TextSpanBox | null>,
  pageWidth: number,
  targetX: number,
): ColumnBounds | null {
  if (!(pageWidth > 0)) return null;
  const present = boxes.filter((box): box is TextSpanBox => box !== null);
  if (present.length < MIN_TEXT_RUNS) return null;

  const binWidth = pageWidth / BINS;
  const spans = (box: TextSpanBox) => box.x1 - box.x0 > pageWidth * SPANNING_RATIO;
  const coverage = new Array<number>(BINS).fill(0);
  for (const box of present) {
    if (spans(box)) continue;
    const from = Math.max(0, Math.floor(box.x0 / binWidth));
    const to = Math.min(BINS - 1, Math.ceil(box.x1 / binWidth) - 1);
    for (let bin = from; bin <= to; bin++) coverage[bin] += 1;
  }

  const bands = columnBins(coverage);
  // On a page cut into columns, the spanning runs belong to none of them: a
  // caption reaching into a column would widen it back towards the full page.
  // A page with one band is a single measure, and there its widest lines are
  // exactly what the reader wants across the screen.
  const single = bands.length === 1;
  const columns: ColumnBounds[] = [];
  for (const band of bands) {
    // Bins are coarse; a column's edge should be the edge of its type, not of
    // the bin holding it, so each band is tightened to the runs centred in it.
    const from = band.from * binWidth;
    const to = (band.to + 1) * binWidth;
    let x0 = Infinity;
    let x1 = -Infinity;
    for (const box of present) {
      if (!single && spans(box)) continue;
      const centre = (box.x0 + box.x1) / 2;
      if (centre < from || centre > to) continue;
      x0 = Math.min(x0, box.x0);
      x1 = Math.max(x1, box.x1);
    }
    if (!Number.isFinite(x0) || !Number.isFinite(x1)) continue;
    // Clamp to the page rather than letting a stray wide run push past the edge.
    const left = Math.max(0, x0);
    const right = Math.min(pageWidth, x1);
    // Page numbers or line numbers down an edge are a band of their own, and
    // nothing anyone wants across the screen. Dropping them here rather than at
    // the end means a tap on one still finds the column beside it.
    if (right - left < pageWidth * MIN_COLUMN_RATIO) continue;
    columns.push({ left, right });
  }
  if (columns.length === 0) return null;

  let best = columns[0];
  let bestGap = Infinity;
  for (const column of columns) {
    const gap = targetX < column.left ? column.left - targetX
      : targetX > column.right ? targetX - column.right
      : 0;
    if (gap < bestGap) { best = column; bestGap = gap; }
  }
  return best;
}

export interface ColumnFitArgs {
  /** Width of the column, in PDF units. */
  columnWidth: number;
  /** Width of the whole page, in PDF units. */
  pageWidth: number;
  /** CSS px the page is drawn at when it is fitted to the surface (zoom 1). */
  fitWidth: number;
  /** CSS px left beside the column so its type does not run into the screen edge. */
  padding?: number;
  maxZoom?: number;
}

/**
 * Zoom, relative to fit-width, that draws `columnWidth` across the surface.
 *
 * Never below 1: a column wider than the page's fitted width (a single-column
 * paper) is already as large as fit-width can make it, and zooming out would
 * only shrink type that is small to begin with.
 */
export function columnFitZoom({
  columnWidth,
  pageWidth,
  fitWidth,
  padding = 12,
  maxZoom = 3,
}: ColumnFitArgs): number {
  if (!(columnWidth > 0) || !(pageWidth > 0) || !(fitWidth > 0)) return 1;
  const usable = Math.max(fitWidth * 0.5, fitWidth - padding);
  const zoom = (usable * pageWidth) / (columnWidth * fitWidth);
  if (!Number.isFinite(zoom)) return 1;
  return Math.round(Math.min(maxZoom, Math.max(1, zoom)) * 100) / 100;
}

/**
 * Narrowest band, as a share of the page, a citation jump zooms to when the
 * passage's column can't be read. The passage itself is the band, widened to
 * this so a one-line quote doesn't end up at the zoom ceiling.
 */
const PASSAGE_FALLBACK_MIN_RATIO = 0.4;

export interface PassageZoomArgs {
  /** The page's text boxes, as `spanBoxes` returns them. */
  boxes: Array<TextSpanBox | null>;
  /** The passage's bounds, as `boundsOfItems` returns them. */
  passage: { x0: number; x1: number };
  pageWidth: number;
  fitWidth: number;
  padding?: number;
  /**
   * Least the jump zooms in. A two-column paper's column fit is well above
   * 2; a single-column paper's column is nearly the page, and fitting it left
   * the quote at about 7px on a phone, as unreadable as no zoom at all.
   */
  minZoom?: number;
  maxZoom?: number;
}

/**
 * Where a citation jump on a phone zooms to: the band of the page to put
 * across the screen (`left` and `width`, PDF units) and the zoom that does it.
 *
 * The band is the passage's column. With no column to be read around it (a
 * page the column finder can't parse), the passage itself is the band. A band
 * too wide to read once fitted is zoomed to `minZoom` anyway, starting at the
 * passage's left edge.
 */
export function passageZoomTarget({
  boxes,
  passage,
  pageWidth,
  fitWidth,
  padding,
  minZoom = 2,
  maxZoom = 3,
}: PassageZoomArgs): { zoom: number; left: number; width: number } {
  const mid = (passage.x0 + passage.x1) / 2;
  const column = detectColumnBounds(boxes, pageWidth, mid);
  const width = column
    ? column.right - column.left
    : Math.min(pageWidth, Math.max(passage.x1 - passage.x0, pageWidth * PASSAGE_FALLBACK_MIN_RATIO));
  let left = column ? column.left : Math.min(Math.max(0, mid - width / 2), pageWidth - width);
  let zoom = columnFitZoom({ columnWidth: width, pageWidth, fitWidth, padding, maxZoom });
  if (zoom < minZoom) {
    zoom = minZoom;
    left = Math.max(0, passage.x0);
  }
  return { zoom, left, width };
}
