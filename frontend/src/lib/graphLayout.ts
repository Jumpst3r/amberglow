/**
 * The citation map's alternative arrangements.
 *
 * Left to itself the map is a force layout, and position means nothing except
 * "these cite each other". That is the right default — it is the arrangement
 * that makes no claim it cannot keep — but it leaves two questions a reader
 * asks of a library unanswerable: *when* (which of these came first, and what
 * followed it) and *where do my collections overlap*.
 *
 * Each arrangement here is one extra force laid over the same physics, pulling
 * every paper towards a target on one or both axes. The links and the charge
 * keep working underneath, so the picture is still recognisably the same graph
 * and a dragged paper still takes its neighbours with it.
 *
 * The arithmetic is here, apart from the canvas, so it can be tested with plain
 * objects — the same reason graphDrift.ts exists.
 */

export type MapLayout = "organic" | "timeline" | "collections";

export const LAYOUT_LABELS: Record<MapLayout, string> = {
  organic: "Organic",
  timeline: "By year",
  collections: "By collection",
};

/** Where a paper should be, on whichever axes the arrangement has a view on. */
export interface Target {
  x?: number;
  y?: number;
}

interface LayoutNode {
  x?: number;
  y?: number;
  vx?: number;
  vy?: number;
}

/**
 * A d3-force that pulls each node towards its own target.
 *
 * `targetOf` may decline (return null) for a node the arrangement has nothing
 * to say about — a paper with no year on the timeline, an outside paper among
 * the collections — and that node is then placed by its links alone, which
 * puts it beside whatever it is connected to. That is a better answer than a
 * made-up coordinate.
 */
export function createTargetForce<N extends LayoutNode>(
  targetOf: (node: N) => Target | null,
  strength = 0.2,
) {
  let nodes: N[] = [];
  let targets: (Target | null)[] = [];

  const force = (alpha: number) => {
    const k = strength * alpha;
    for (let i = 0; i < nodes.length; i++) {
      const t = targets[i];
      if (!t) continue;
      const n = nodes[i];
      if (t.x != null) n.vx = (n.vx ?? 0) + (t.x - (n.x ?? 0)) * k;
      if (t.y != null) n.vy = (n.vy ?? 0) + (t.y - (n.y ?? 0)) * k;
    }
  };

  force.initialize = (ns: N[]) => {
    nodes = ns;
    targets = ns.map(targetOf);
  };

  return force;
}

/** Graph units one year takes on the timeline. */
export const YEAR_SPACING = 34;

/**
 * The span of years the timeline is laid out over.
 *
 * The span is capped: one 1950s classic in a library of recent work would
 * otherwise stretch the axis until every paper the reader actually works with
 * is a smear at its right-hand end. Anything older is held at the left edge,
 * where it still reads as "earliest".
 */
export interface YearAxis {
  min: number;
  max: number;
  /** The x a given year sits at, clamped into the span. */
  x: (year: number) => number;
}

const MAX_YEAR_SPAN = 40;

export function yearAxis(years: number[]): YearAxis | null {
  if (years.length === 0) return null;
  let max = -Infinity;
  let min = Infinity;
  for (const y of years) {
    if (y > max) max = y;
    if (y < min) min = y;
  }
  min = Math.max(min, max - MAX_YEAR_SPAN);
  const mid = (min + max) / 2;
  return {
    min,
    max,
    x: (year) => (Math.min(max, Math.max(min, year)) - mid) * YEAR_SPACING,
  };
}

/** The years worth a gridline: every one on a short axis, every fifth on a long one. */
export function yearTicks(axis: YearAxis): number[] {
  const step = axis.max - axis.min > 12 ? 5 : axis.max - axis.min > 5 ? 2 : 1;
  const out: number[] = [];
  for (let y = Math.ceil(axis.min / step) * step; y <= axis.max; y += step) out.push(y);
  return out;
}

/**
 * Where each collection's papers gather when the map is arranged by collection:
 * evenly round a circle, wide enough that neighbouring groups stay apart.
 *
 * Only collections that have papers on the map get a seat, in the order given,
 * so the arrangement does not reshuffle when an empty collection is added.
 */
export function collectionCentres(collections: string[], perCollection: Map<string, number>): Map<string, Target> {
  const present = collections.filter((c) => (perCollection.get(c) ?? 0) > 0);
  const out = new Map<string, Target>();
  if (present.length === 0) return out;
  if (present.length === 1) {
    out.set(present[0], { x: 0, y: 0 });
    return out;
  }
  const biggest = Math.max(...present.map((c) => perCollection.get(c) ?? 0));
  // Room for the largest group's own spread, on a ring with a seat each.
  const radius = Math.max(140, (Math.sqrt(biggest) * 26 * present.length) / Math.PI);
  present.forEach((c, i) => {
    const a = (i / present.length) * Math.PI * 2 - Math.PI / 2;
    out.set(c, { x: Math.cos(a) * radius, y: Math.sin(a) * radius });
  });
  return out;
}
