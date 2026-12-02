/**
 * The citation map's idle motion.
 *
 * A force-directed graph that has finished settling is indistinguishable from a
 * PNG, and a PNG is not something anyone thinks to grab. The map is meant to be
 * pulled about — that is how a reader gets a cluster out of a hairball — so at
 * rest it keeps breathing: every paper wanders a little around the spot the
 * physics put it in, and the whole picture stays exactly where it was.
 *
 * Two rules make that "a little" rather than "away":
 *
 *   - the wander is a sum of two slow sines per axis, at frequencies that do
 *     not divide into each other, so it never lands in a visible loop and never
 *     accumulates into a direction;
 *   - every node is tethered to the position it settled at, by a spring weak
 *     enough to be invisible and firm enough that a paper cannot drift off.
 *
 * The arithmetic lives here, apart from the canvas, because "gentle" is a
 * property you can actually assert: bounded, deterministic, and pulling back
 * towards the anchor rather than away from it.
 */

const TAU = Math.PI * 2;

/** One node's wander: two frequencies and two phases, fixed for its lifetime. */
export interface DriftPhase {
  f1: number;
  f2: number;
  p1: number;
  p2: number;
}

/**
 * A node as the drift force needs to see it.
 *
 * Structural rather than imported from the renderer: the force only ever
 * touches position, velocity and its own bookkeeping, and saying so in the type
 * is what keeps it testable with plain objects.
 */
export interface DriftNode {
  x?: number;
  y?: number;
  vx?: number;
  vy?: number;
  /** Set by the renderer while a node is pinned under the pointer. */
  fx?: number | null;
  fy?: number | null;
  __drift?: DriftPhase;
  __anchorX?: number;
  __anchorY?: number;
}

/** A cheap integer hash, so a node's wander is stable across re-renders. */
function hash(n: number): number {
  let h = (n ^ 0x9e3779b9) >>> 0;
  h = Math.imul(h ^ (h >>> 16), 0x85ebca6b) >>> 0;
  h = Math.imul(h ^ (h >>> 13), 0xc2b2ae35) >>> 0;
  return ((h ^ (h >>> 16)) >>> 0) / 4294967296;
}

/**
 * The wander one node is assigned, derived from its index.
 *
 * Derived rather than random so that a re-render, a theme flip or a second
 * mount does not visibly re-roll the motion of the whole graph. The two
 * frequencies are deliberately drawn from non-overlapping bands: equal ones
 * would beat against each other into an obvious pulse.
 */
export function driftPhase(index: number): DriftPhase {
  const a = hash(index * 2 + 1);
  const b = hash(index * 2 + 2);
  return {
    f1: 0.62 + a * 0.76,
    f2: 0.23 + b * 0.31,
    p1: a * TAU,
    p2: b * TAU,
  };
}

/**
 * The unit wander at time `t`, before amplitude.
 *
 * The axes take the two frequencies in opposite order, so a node traces a
 * lopsided figure rather than sliding along the diagonal — which is what a
 * field of nodes sharing one waveform looks like, and it reads as the whole
 * canvas sloshing.
 */
export function driftImpulse(phase: DriftPhase, t: number): { dx: number; dy: number } {
  return {
    dx: Math.cos(t * phase.f1 + phase.p1) + 0.6 * Math.cos(t * phase.f2 + phase.p2),
    dy: Math.sin(t * phase.f2 + phase.p1) + 0.6 * Math.sin(t * phase.f1 + phase.p2),
  };
}

/** The largest value `driftImpulse` can return on either axis. */
export const DRIFT_IMPULSE_MAX = 1.6;

export interface DriftOptions {
  /**
   * Velocity added per tick, in graph units.
   *
   * With the tether below this settles into about 10 units of travel — roughly
   * a third of the 26-unit distance the layout puts between linked papers, and
   * two or three pixels at the zoom the whole library is framed at. Enough to
   * read as alive; nowhere near enough to restructure anything.
   */
  amplitude?: number;
  /** How hard a node is pulled back to where it settled, per tick. */
  tether?: number;
  /** How fast the wander advances per tick. Slow: this is breathing, not jitter. */
  speed?: number;
  /**
   * Asked every tick; while it answers true the wander stops and only the
   * tether acts, so every paper comes to rest where it settled.
   *
   * A target that moves is a poor target. The map breathes to say it can be
   * grabbed, and once the pointer is over it that has been said — from then on
   * the motion is only in the way of the paper the reader is reaching for. It
   * is also how a reader who has asked for reduced motion gets a still map.
   */
  paused?: () => boolean;
}

/**
 * A d3-force that makes the settled graph breathe.
 *
 * It ignores the simulation's alpha on purpose. Alpha is d3's "how unfinished
 * is this layout", and it decays to nothing — a drift scaled by it would fade
 * out a few seconds after it started, which is the one thing this must not do.
 * The renderer re-heats the simulation when it runs down, and the motion
 * carries on unchanged across that seam because of this.
 *
 * Nodes held under the pointer are skipped: while someone is dragging a paper,
 * the only thing that should move it is them.
 */
export function createDriftForce(opts: DriftOptions = {}) {
  const { amplitude = 0.12, tether = 0.02, speed = 0.011, paused } = opts;

  let nodes: DriftNode[] = [];
  let ticks = 0;

  const force = () => {
    // Time stands still while paused, so the wander resumes from where it
    // left off rather than jumping to wherever it would have been.
    const still = paused?.() ?? false;
    if (!still) ticks++;
    const t = ticks * speed;
    const amp = still ? 0 : amplitude;
    for (let i = 0; i < nodes.length; i++) {
      const n = nodes[i];
      if (n.fx != null || n.fy != null) continue;
      const { dx, dy } = driftImpulse(n.__drift ?? driftPhase(i), t);
      n.vx = (n.vx ?? 0) + dx * amp + ((n.__anchorX ?? 0) - (n.x ?? 0)) * tether;
      n.vy = (n.vy ?? 0) + dy * amp + ((n.__anchorY ?? 0) - (n.y ?? 0)) * tether;
    }
  };

  /**
   * d3 calls this when the force is installed, which is exactly when the map
   * enters its idle state — so this is also where "where it settled" is
   * recorded. Re-installing the force after the reader has dragged something
   * therefore re-anchors to the new arrangement rather than hauling the graph
   * back to the one it had on load.
   */
  force.initialize = (ns: DriftNode[]) => {
    nodes = ns;
    for (let i = 0; i < ns.length; i++) {
      const n = ns[i];
      n.__drift = n.__drift ?? driftPhase(i);
      n.__anchorX = n.x ?? 0;
      n.__anchorY = n.y ?? 0;
    }
  };

  return force;
}
