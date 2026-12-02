import { spanBoxes, type TextSpanBox } from "./columnZoom";
import type { TextItem } from "./types";

/**
 * Geometry for the cited-passage outline.
 *
 * A citation jump used to paint the passage the way an annotation is painted:
 * a wash on every text run. pdf.js emits a run per word or line fragment, so
 * the passage read as a row of separate chips, in the same palette as the
 * reader's own highlights. The passage is instead drawn as one outline per
 * block of text it covers — the shape a text selection has, one per column
 * when the passage crosses a column break — which says "this is the quoted
 * passage" rather than "somebody highlighted these words".
 *
 * Pure and in PDF units, like columnZoom.ts: the viewer draws the result in
 * an SVG whose viewBox is the page, so it scales with zoom for free.
 */

/** A run, line or block, in PDF units with the origin at the page's top-left. */
export interface PassageRect {
  x0: number;
  x1: number;
  top: number;
  bottom: number;
}

/** A block of consecutive passage lines in one column, top to bottom. */
export interface PassageBlock extends PassageRect {
  lines: PassageRect[];
  /** Tallest line in the block. */
  lineHeight: number;
}

export type Point = readonly [number, number];

/**
 * Horizontal distance, in line heights, past which two runs at the same height
 * are in different columns rather than on one line. A word space is a fraction
 * of a line height; a column gutter is a few of them.
 */
const SAME_LINE_GAP = 2.5;

/** Vertical gap, in line heights, a block may skip and still read as one paragraph. */
const SAME_BLOCK_GAP = 1.1;

/**
 * How close, in line heights, a line's end has to come to the block's edge to
 * be squared up to it. Justified text is ragged by a hair and ragged-right text
 * by a word; following either makes the outline look chewed.
 */
const SNAP = 1.5;

/**
 * Share of a run's height that hangs below its baseline. pdf.js reports a run
 * from its baseline up, so an outline drawn to that box cuts through every
 * descender on the passage's last line.
 */
const DESCENT = 0.24;

/**
 * Blocks the cited runs form on a page: runs grouped into lines, lines into
 * blocks of consecutive lines in the same column.
 */
export function passageBlocks(
  boxes: Array<TextSpanBox | null>,
  indices: Iterable<number>,
): PassageBlock[] {
  const runs: TextSpanBox[] = [];
  for (const i of indices) {
    const b = boxes[i];
    if (b && b.height > 0 && b.x1 > b.x0) runs.push({ ...b, height: b.height * (1 + DESCENT) });
  }
  if (runs.length === 0) return [];
  runs.sort((a, b) => a.top - b.top || a.x0 - b.x0);

  // 1. Lines: a run joins a line when its middle sits within the line's band
  //    and it is not a column away from it.
  const lines: Array<PassageRect & { lh: number }> = [];
  for (const r of runs) {
    const mid = r.top + r.height / 2;
    const line = lines.find((l) =>
      mid >= l.top && mid <= l.bottom
      && r.x0 - l.x1 <= SAME_LINE_GAP * l.lh
      && l.x0 - r.x1 <= SAME_LINE_GAP * l.lh,
    );
    if (line) {
      line.x0 = Math.min(line.x0, r.x0);
      line.x1 = Math.max(line.x1, r.x1);
      line.top = Math.min(line.top, r.top);
      line.bottom = Math.max(line.bottom, r.top + r.height);
      line.lh = Math.max(line.lh, r.height);
    } else {
      lines.push({ x0: r.x0, x1: r.x1, top: r.top, bottom: r.top + r.height, lh: r.height });
    }
  }
  lines.sort((a, b) => a.top - b.top || a.x0 - b.x0);

  // 2. Blocks: a line joins the block it sits just under and shares a column with.
  const blocks: PassageBlock[] = [];
  for (const l of lines) {
    const block = blocks.find((b) =>
      l.top - b.bottom <= SAME_BLOCK_GAP * Math.max(b.lineHeight, l.lh)
      && l.top >= b.top
      && l.x0 < b.x1 && l.x1 > b.x0,
    );
    const line: PassageRect = { x0: l.x0, x1: l.x1, top: l.top, bottom: l.bottom };
    if (block) {
      block.x0 = Math.min(block.x0, l.x0);
      block.x1 = Math.max(block.x1, l.x1);
      block.bottom = Math.max(block.bottom, l.bottom);
      block.lineHeight = Math.max(block.lineHeight, l.lh);
      block.lines.push(line);
    } else {
      blocks.push({ ...line, lines: [line], lineHeight: l.lh });
    }
  }
  return blocks;
}

/**
 * Outline of a block, the shape a text selection has: the first line may start
 * part-way in, the last may stop part-way across, and every line between runs
 * the block's full measure.
 *
 * Returns closed polygons (clockwise, y down), grown by `pad`. Two lines that
 * do not overlap — a passage starting late on one line and stopping early on
 * the next — are two shapes rather than a bow-tie.
 */
export function blockOutline(block: PassageBlock, pad: { x: number; y: number }): Point[][] {
  const { lines, lineHeight: lh } = block;
  const X0 = block.x0 - pad.x;
  const X1 = block.x1 + pad.x;
  const snap = lh * SNAP;
  const first = lines[0];
  const last = lines[lines.length - 1];
  const top = first.top - pad.y;
  const bottom = last.bottom + pad.y;

  if (lines.length === 1) return [rectPoints(first.x0 - pad.x, top, first.x1 + pad.x, bottom)];

  const a = first.x0 - block.x0 <= snap ? X0 : first.x0 - pad.x;
  const b = block.x1 - last.x1 <= snap ? X1 : last.x1 + pad.x;
  // Seams between the first line and the next, and the last and the one before.
  const seamTop = (first.bottom + lines[1].top) / 2;
  const seamBottom = (lines[lines.length - 2].bottom + last.top) / 2;

  if (lines.length === 2 && b <= a) {
    return [rectPoints(a, top, X1, seamTop), rectPoints(X0, seamBottom, b, bottom)];
  }

  return [clean([
    [a, top], [X1, top], [X1, seamBottom], [b, seamBottom],
    [b, bottom], [X0, bottom], [X0, seamTop], [a, seamTop],
  ])];
}

function rectPoints(x0: number, y0: number, x1: number, y1: number): Point[] {
  return [[x0, y0], [x1, y0], [x1, y1], [x0, y1]];
}

/** Drop repeated and collinear vertices, so every corner left is a real turn. */
function clean(points: Point[]): Point[] {
  const eps = 1e-6;
  const same = (p: Point, q: Point) => Math.abs(p[0] - q[0]) <= eps && Math.abs(p[1] - q[1]) <= eps;
  const out: Point[] = [];
  for (const p of points) if (out.length === 0 || !same(out[out.length - 1], p)) out.push(p);
  while (out.length > 1 && same(out[0], out[out.length - 1])) out.pop();
  for (let i = 0; out.length > 3 && i < out.length;) {
    const p = out[(i + out.length - 1) % out.length];
    const c = out[i];
    const n = out[(i + 1) % out.length];
    const cross = (c[0] - p[0]) * (n[1] - c[1]) - (c[1] - p[1]) * (n[0] - c[0]);
    if (Math.abs(cross) <= eps) { out.splice(i, 1); i = 0; } else i++;
  }
  return out;
}

/** SVG path for a closed polygon with every corner, convex or concave, rounded to `radius`. */
export function roundedPath(points: readonly Point[], radius: number): string {
  const n = points.length;
  if (n < 3) return "";
  const fmt = (v: number) => String(Math.round(v * 100) / 100);
  let d = "";
  for (let i = 0; i < n; i++) {
    const p = points[(i + n - 1) % n];
    const c = points[i];
    const q = points[(i + 1) % n];
    const lenIn = Math.hypot(c[0] - p[0], c[1] - p[1]);
    const lenOut = Math.hypot(q[0] - c[0], q[1] - c[1]);
    const r = Math.min(radius, lenIn / 2, lenOut / 2);
    const ax = c[0] + ((p[0] - c[0]) / lenIn) * r;
    const ay = c[1] + ((p[1] - c[1]) / lenIn) * r;
    const bx = c[0] + ((q[0] - c[0]) / lenOut) * r;
    const by = c[1] + ((q[1] - c[1]) / lenOut) * r;
    d += `${i === 0 ? "M" : "L"}${fmt(ax)} ${fmt(ay)}Q${fmt(c[0])} ${fmt(c[1])} ${fmt(bx)} ${fmt(by)}`;
  }
  return `${d}Z`;
}

/**
 * The SVG transform that draws page-space geometry onto a page shown rotated
 * `rotate` degrees clockwise, and the size of the rotated page (the viewBox).
 */
export function rotationTransform(
  rotate: number,
  width: number,
  height: number,
): { transform: string | undefined; width: number; height: number } {
  switch (((rotate % 360) + 360) % 360) {
    case 90: return { transform: `translate(${height} 0) rotate(90)`, width: height, height: width };
    case 180: return { transform: `translate(${width} ${height}) rotate(180)`, width, height };
    case 270: return { transform: `translate(0 ${width}) rotate(270)`, width: height, height: width };
    default: return { transform: undefined, width, height };
  }
}

/** One page's cited passage, as outline paths in the page's own PDF units. */
export interface CitedOutline {
  paths: string[];
  width: number;
  height: number;
  tab: readonly [number, number];
}

/** The outline around the matched text items of one page, or null if none can be drawn. */
export function citedOutline(
  items: TextItem[],
  dims: { width: number; height: number },
  indices: Iterable<number>,
): CitedOutline | null {
  const blocks = passageBlocks(spanBoxes(items, dims.height), indices);
  if (blocks.length === 0) return null;
  const lh = Math.min(...blocks.map((bl) => bl.lineHeight));
  const polygons = blocks.flatMap((bl) => blockOutline(bl, { x: lh * 0.4, y: lh * 0.12 }));
  return {
    paths: polygons.map((poly) => roundedPath(poly, lh * 0.3)),
    width: dims.width,
    height: dims.height,
    tab: polygons[0][0],
  };
}
