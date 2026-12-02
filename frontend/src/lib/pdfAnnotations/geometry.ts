import type { HighlightColor } from "../highlights";
import type { ItemRanges } from "../../components/pdf/textMatching";

/**
 * Geometry between the two ways an annotation is described.
 *
 * In the app an annotation is a run of text: per pdf.js text item, a character
 * range. In a PDF file it is a set of quadrilaterals in the page's user space.
 * Writing an annotated PDF turns the first into the second; reading one turns
 * the second back into the first. Both directions go through the same
 * character-offset estimate, so a mark written out and read back lands on the
 * characters it started on.
 */

/** The fields of a pdf.js text item this module reads. */
export interface PdfTextItem {
  str: string;
  /** `[a, b, c, d, e, f]`: the text matrix, in PDF user space. */
  transform: number[];
  /** Advance width of the whole string along its baseline, in PDF units. */
  width: number;
  /** Font height, in PDF units. */
  height: number;
  fontName?: string;
  hasEOL?: boolean;
}

/** Width of `text` in `fontFamily`, in any unit: only ratios are used. */
export type MeasureText = (text: string, fontFamily: string) => number;

/**
 * Four corners of a stretch of text, in PDF user space, relative to the
 * direction the text runs in: bottom-left, bottom-right, top-right, top-left.
 */
export type Quad = [number, number, number, number, number, number, number, number];

export interface Rect {
  minX: number;
  minY: number;
  maxX: number;
  maxY: number;
}

/** Share of the font height drawn below and above the baseline. */
const DESCENT = 0.22;
const ASCENT = 0.82;

/** Without a canvas, every character is taken to be as wide as the next. */
export const measureByLength: MeasureText = (text) => text.length;

let measureCanvas: CanvasRenderingContext2D | null | undefined;

/**
 * Measure with a canvas, the way pdf.js lays out its text layer: in the
 * generic family the PDF's font maps to, then scaled to the width the PDF
 * states. Falls back to counting characters where there is no canvas.
 */
export const measureWithCanvas: MeasureText = (text, fontFamily) => {
  if (measureCanvas === undefined) {
    try {
      measureCanvas = typeof document !== "undefined" ? document.createElement("canvas").getContext("2d") : null;
    } catch {
      measureCanvas = null;
    }
  }
  if (!measureCanvas) return text.length;
  measureCanvas.font = `100px ${fontFamily || "sans-serif"}`;
  const width = measureCanvas.measureText(text).width;
  return width > 0 ? width : text.length;
};

interface ItemFrame {
  /** Baseline origin. */
  ox: number;
  oy: number;
  /** Unit vector along the baseline, and the one perpendicular to it (towards the ascenders). */
  ux: number;
  uy: number;
  vx: number;
  vy: number;
  width: number;
  height: number;
}

function frameOf(item: PdfTextItem): ItemFrame | null {
  const t = item.transform;
  if (!t || t.length < 6) return null;
  const len = Math.hypot(t[0], t[1]);
  if (!len) return null;
  const ux = t[0] / len;
  const uy = t[1] / len;
  let vx = -uy;
  let vy = ux;
  // A mirrored text matrix puts the ascenders on the other side of the baseline.
  if (t[2] * vx + t[3] * vy < 0) { vx = -vx; vy = -vy; }
  const height = item.height || Math.hypot(t[2], t[3]) || len;
  return { ox: t[4], oy: t[5], ux, uy, vx, vy, width: item.width || 0, height };
}

/** How far along the item's baseline character `index` starts, in PDF units. */
function offsetAt(item: PdfTextItem, index: number, measure: MeasureText, family: string): number {
  const n = item.str.length;
  if (index <= 0 || n === 0) return 0;
  if (index >= n) return item.width;
  const total = measure(item.str, family);
  if (!(total > 0)) return (item.width * index) / n;
  return (item.width * measure(item.str.slice(0, index), family)) / total;
}

function point(f: ItemFrame, along: number, up: number): [number, number] {
  return [f.ox + f.ux * along + f.vx * up, f.oy + f.uy * along + f.vy * up];
}

export type FontFamilies = Map<string, string> | undefined;

const familyOf = (item: PdfTextItem, families: FontFamilies) =>
  (item.fontName && families?.get(item.fontName)) || "sans-serif";

export function quadRect(q: Quad): Rect {
  return {
    minX: Math.min(q[0], q[2], q[4], q[6]),
    maxX: Math.max(q[0], q[2], q[4], q[6]),
    minY: Math.min(q[1], q[3], q[5], q[7]),
    maxY: Math.max(q[1], q[3], q[5], q[7]),
  };
}

export function unionRects(rects: Rect[]): Rect | null {
  if (rects.length === 0) return null;
  const out = { ...rects[0] };
  for (const r of rects) {
    out.minX = Math.min(out.minX, r.minX);
    out.minY = Math.min(out.minY, r.minY);
    out.maxX = Math.max(out.maxX, r.maxX);
    out.maxY = Math.max(out.maxY, r.maxY);
  }
  return out;
}

interface LineRun {
  frame: ItemFrame;
  /** Extent along the baseline, measured from the first item's origin. */
  from: number;
  to: number;
  height: number;
}

/**
 * The quads covering `ranges` on a page: one per line of text, so a sentence
 * is a few clean bars rather than a box per word.
 */
export function rangesToQuads(
  items: PdfTextItem[],
  ranges: ItemRanges,
  measure: MeasureText = measureByLength,
  families?: FontFamilies,
): Quad[] {
  const runs: LineRun[] = [];
  for (const idx of [...ranges.keys()].sort((a, b) => a - b)) {
    const item = items[idx];
    const range = ranges.get(idx);
    if (!item || !range) continue;
    const frame = frameOf(item);
    if (!frame || frame.width <= 0) continue;
    const family = familyOf(item, families);
    const start = offsetAt(item, Math.max(0, range[0]), measure, family);
    const end = offsetAt(item, Math.min(item.str.length, range[1]), measure, family);
    if (end - start <= 0) continue;

    const last = runs[runs.length - 1];
    if (last) {
      const lf = last.frame;
      const sameDirection = Math.abs(lf.ux - frame.ux) < 0.01 && Math.abs(lf.uy - frame.uy) < 0.01;
      // This item's origin in the previous run's frame.
      const dx = frame.ox - lf.ox;
      const dy = frame.oy - lf.oy;
      const along = dx * lf.ux + dy * lf.uy;
      const up = dx * lf.vx + dy * lf.vy;
      const h = Math.max(last.height, frame.height);
      const gap = along + start - last.to;
      if (sameDirection && Math.abs(up) < h * 0.35 && gap > -h * 0.5 && gap < h * 1.6) {
        last.to = Math.max(last.to, along + end);
        last.height = h;
        continue;
      }
    }
    runs.push({ frame, from: start, to: end, height: frame.height });
  }

  return runs.map(({ frame, from, to, height }) => {
    const bl = point(frame, from, -DESCENT * height);
    const br = point(frame, to, -DESCENT * height);
    const tr = point(frame, to, ASCENT * height);
    const tl = point(frame, from, ASCENT * height);
    return [...bl, ...br, ...tr, ...tl] as Quad;
  });
}

/**
 * The character ranges lying under `rects` on a page: the inverse of
 * `rangesToQuads`, for annotations read out of a PDF. A character belongs to a
 * rectangle when its centre is inside it, so a quad drawn a little generously
 * (most are) does not pick up the neighbouring line or the next word.
 */
export function rectsToRanges(
  items: PdfTextItem[],
  rects: Rect[],
  measure: MeasureText = measureByLength,
  families?: FontFamilies,
): ItemRanges {
  const out = new Map<number, [number, number]>();
  if (rects.length === 0) return out;
  for (let idx = 0; idx < items.length; idx++) {
    const item = items[idx];
    if (!item.str) continue;
    const frame = frameOf(item);
    if (!frame || frame.width <= 0) continue;
    const mid = point(frame, 0, (ASCENT - DESCENT) * frame.height * 0.5);
    const endMid = point(frame, frame.width, (ASCENT - DESCENT) * frame.height * 0.5);
    const itemMinX = Math.min(mid[0], endMid[0]);
    const itemMaxX = Math.max(mid[0], endMid[0]);
    const itemMinY = Math.min(mid[1], endMid[1]);
    const itemMaxY = Math.max(mid[1], endMid[1]);
    const candidates = rects.filter((r) =>
      itemMaxX >= r.minX && itemMinX <= r.maxX && itemMaxY >= r.minY && itemMinY <= r.maxY);
    if (candidates.length === 0) continue;

    const family = familyOf(item, families);
    const n = item.str.length;
    let first = -1;
    let last = -1;
    let prev = 0;
    for (let k = 0; k < n; k++) {
      const next = offsetAt(item, k + 1, measure, family);
      const [cx, cy] = point(frame, (prev + next) / 2, (ASCENT - DESCENT) * frame.height * 0.5);
      prev = next;
      if (!candidates.some((r) => cx >= r.minX && cx <= r.maxX && cy >= r.minY && cy <= r.maxY)) continue;
      if (first === -1) first = k;
      last = k;
    }
    if (first !== -1) out.set(idx, [first, last + 1]);
  }
  return out;
}

/** The text a set of ranges covers, read in item order with the page's own spacing. */
export function textOfRanges(items: PdfTextItem[], ranges: ItemRanges): string {
  let out = "";
  let prevIdx = -1;
  for (const idx of [...ranges.keys()].sort((a, b) => a - b)) {
    const item = items[idx];
    const range = ranges.get(idx);
    if (!item || !range) continue;
    const piece = item.str.slice(range[0], range[1]);
    if (!piece) continue;
    if (out && prevIdx !== -1) {
      // Items in between that were skipped (a line break item, a lone space)
      // still separate the words either side of them.
      let breaks = idx - prevIdx > 1;
      for (let k = prevIdx; k < idx && !breaks; k++) if (items[k]?.hasEOL) breaks = true;
      // A line that ends in a hyphen carries on in the next one: "layout-" +
      // "aware" is one word, not two.
      if (breaks && !/[\s-]$/.test(out) && !/^\s/.test(piece)) out += " ";
    }
    out += piece;
    prevIdx = idx;
  }
  return out.replace(/\s+/g, " ").trim();
}

/** Page text either side of a set of ranges, for telling repeated phrases apart. */
export function contextOfRanges(
  items: PdfTextItem[],
  ranges: ItemRanges,
  length: number,
): { contextBefore: string; contextAfter: string } {
  const keys = [...ranges.keys()].sort((a, b) => a - b);
  if (keys.length === 0) return { contextBefore: "", contextAfter: "" };
  const firstIdx = keys[0];
  const lastIdx = keys[keys.length - 1];
  const squash = (s: string) => s.replace(/\s+/g, " ");
  let before = "";
  for (let k = firstIdx - 1; k >= 0 && before.length < length * 2; k--) before = `${items[k].str} ${before}`;
  before += items[firstIdx].str.slice(0, ranges.get(firstIdx)![0]);
  let after = items[lastIdx].str.slice(ranges.get(lastIdx)![1]);
  for (let k = lastIdx + 1; k < items.length && after.length < length * 2; k++) after += ` ${items[k].str}`;
  return {
    contextBefore: squash(before).trimStart().slice(-length),
    contextAfter: squash(after).trimEnd().slice(0, length),
  };
}

/**
 * The line of text nearest a point: where a note that isn't attached to any
 * text (a sticky note, a typed comment) gets anchored.
 */
export function nearestLineRanges(items: PdfTextItem[], x: number, y: number): ItemRanges {
  let best = -1;
  let bestDistance = Infinity;
  for (let idx = 0; idx < items.length; idx++) {
    const item = items[idx];
    if (!item.str.trim()) continue;
    const frame = frameOf(item);
    if (!frame || frame.width <= 0) continue;
    const [ax, ay] = point(frame, 0, frame.height * 0.3);
    const [bx, by] = point(frame, frame.width, frame.height * 0.3);
    // Distance from the point to the item's midline segment; vertical distance
    // counts double, so the line beside a margin note beats the one above it.
    const dx = bx - ax;
    const dy = by - ay;
    const lengthSq = dx * dx + dy * dy || 1;
    const t = Math.max(0, Math.min(1, ((x - ax) * dx + (y - ay) * dy) / lengthSq));
    const px = ax + t * dx;
    const py = ay + t * dy;
    const distance = Math.hypot(x - px, (y - py) * 2);
    if (distance < bestDistance) { bestDistance = distance; best = idx; }
  }
  const out = new Map<number, [number, number]>();
  if (best === -1) return out;
  const anchor = frameOf(items[best])!;
  // Grow over the neighbours on the same baseline, so the anchor is a readable
  // phrase rather than whichever fragment the PDF happened to cut there.
  const sameLine = (idx: number) => {
    const item = items[idx];
    const frame = item && frameOf(item);
    if (!frame) return false;
    const up = (frame.ox - anchor.ox) * anchor.vx + (frame.oy - anchor.oy) * anchor.vy;
    return Math.abs(up) < anchor.height * 0.35;
  };
  let from = best;
  let to = best;
  let chars = items[best].str.length;
  while (chars < 60 && to + 1 < items.length && sameLine(to + 1)) { to++; chars += items[to].str.length; }
  while (chars < 60 && from > 0 && sameLine(from - 1)) { from--; chars += items[from].str.length; }
  for (let idx = from; idx <= to; idx++) if (items[idx].str) out.set(idx, [0, items[idx].str.length]);
  return out;
}

/** The palette colour closest to an RGB colour (0–255 per channel) from a PDF. */
export function nearestHighlightColor(rgb: ArrayLike<number> | null | undefined): HighlightColor {
  if (!rgb || rgb.length < 3) return "amber";
  const r = rgb[0] / 255;
  const g = rgb[1] / 255;
  const b = rgb[2] / 255;
  const max = Math.max(r, g, b);
  const min = Math.min(r, g, b);
  const delta = max - min;
  // Greys and near-whites carry no hue to map; they read as the default marker.
  if (delta < 0.12) return "amber";
  let hue: number;
  if (max === r) hue = ((g - b) / delta) % 6;
  else if (max === g) hue = (b - r) / delta + 2;
  else hue = (r - g) / delta + 4;
  hue = (hue * 60 + 360) % 360;
  if (hue < 15 || hue >= 320) return "red";
  if (hue < 70) return "amber";
  if (hue < 150) return "green";
  if (hue < 195) return "teal";
  if (hue < 255) return "blue";
  return "purple";
}
