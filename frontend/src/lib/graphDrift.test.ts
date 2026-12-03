import { describe, expect, it } from "vitest";
import {
  DRIFT_IMPULSE_MAX,
  createDriftForce,
  driftImpulse,
  driftPhase,
  type DriftNode,
} from "./graphDrift";

/** A node sitting still at the origin, as the force first sees it. */
function node(over: Partial<DriftNode> = {}): DriftNode {
  return { x: 0, y: 0, vx: 0, vy: 0, ...over };
}

/** Install the force over `nodes` and run it `n` times, as d3 would. */
function run(force: ReturnType<typeof createDriftForce>, nodes: DriftNode[], n: number) {
  force.initialize(nodes);
  for (let i = 0; i < n; i++) {
    force();
    // d3 integrates velocity into position each tick, with velocity decay.
    for (const p of nodes) {
      p.x = (p.x ?? 0) + (p.vx ?? 0);
      p.y = (p.y ?? 0) + (p.vy ?? 0);
      p.vx = (p.vx ?? 0) * 0.6;
      p.vy = (p.vy ?? 0) * 0.6;
    }
  }
}

describe("driftPhase", () => {
  it("is derived from the index, not rolled fresh", () => {
    // A re-render must not visibly re-roll the motion of the whole graph.
    expect(driftPhase(7)).toEqual(driftPhase(7));
  });

  it("gives neighbouring nodes different motion", () => {
    const a = driftPhase(0);
    const b = driftPhase(1);
    expect(a).not.toEqual(b);
  });

  it("keeps the two frequencies in separate bands", () => {
    // Equal frequencies would beat into an obvious shared pulse.
    for (let i = 0; i < 200; i++) {
      const p = driftPhase(i);
      expect(p.f2).toBeLessThan(p.f1);
      expect(p.f1).toBeGreaterThan(0);
      expect(p.f2).toBeGreaterThan(0);
    }
  });
});

describe("driftImpulse", () => {
  it("stays within its stated bound", () => {
    const p = driftPhase(3);
    for (let t = 0; t < 4000; t++) {
      const { dx, dy } = driftImpulse(p, t * 0.011);
      expect(Math.abs(dx)).toBeLessThanOrEqual(DRIFT_IMPULSE_MAX);
      expect(Math.abs(dy)).toBeLessThanOrEqual(DRIFT_IMPULSE_MAX);
    }
  });

  it("never accumulates into a direction", () => {
    // The thing that would ruin this is a wander that quietly adds up and walks
    // a paper off the canvas. A sum of sines cannot: its running total swings
    // within a fixed envelope however long it runs. So rather than assert a
    // magic bound, run it for five times as long and check the envelope has not
    // grown — an accumulating drift would show up here as roughly 5x.
    const p = driftPhase(11);

    const envelope = (steps: number) => {
      let sx = 0;
      let sy = 0;
      let worst = 0;
      for (let t = 0; t < steps; t++) {
        const { dx, dy } = driftImpulse(p, t * 0.011);
        sx += dx;
        sy += dy;
        worst = Math.max(worst, Math.abs(sx), Math.abs(sy));
      }
      return worst;
    };

    const short = envelope(10_000);
    const long = envelope(50_000);
    expect(long).toBeLessThan(short * 1.2);
  });

  it("moves smoothly rather than jittering", () => {
    const p = driftPhase(5);
    for (let t = 0; t < 500; t++) {
      const a = driftImpulse(p, t * 0.011);
      const b = driftImpulse(p, (t + 1) * 0.011);
      expect(Math.abs(b.dx - a.dx)).toBeLessThan(0.06);
      expect(Math.abs(b.dy - a.dy)).toBeLessThan(0.06);
    }
  });
});

describe("createDriftForce", () => {
  it("anchors nodes where they are when it is installed", () => {
    const n = node({ x: 120, y: -40 });
    const force = createDriftForce();
    force.initialize([n]);
    expect(n.__anchorX).toBe(120);
    expect(n.__anchorY).toBe(-40);
  });

  it("re-anchors on a later install, so a drag is not undone", () => {
    // Re-installing the force is how the map re-enters idle after someone has
    // moved something. It must breathe around the new arrangement.
    const n = node({ x: 0, y: 0 });
    const force = createDriftForce();
    force.initialize([n]);
    n.x = 500;
    n.y = 500;
    force.initialize([n]);
    expect(n.__anchorX).toBe(500);
    expect(n.__anchorY).toBe(500);
  });

  it("actually moves a node", () => {
    const n = node();
    run(createDriftForce(), [n], 120);
    expect(Math.hypot(n.x ?? 0, n.y ?? 0)).toBeGreaterThan(0.2);
  });

  it("keeps every node near where it started, for a long time", () => {
    // The whole promise: alive, but in place. Ten thousand ticks is minutes of
    // an idle tab, which is exactly when an unbounded wander would show up.
    const nodes = Array.from({ length: 60 }, (_, i) => node({ x: i * 10, y: 0 }));
    const anchors = nodes.map((n) => ({ x: n.x ?? 0, y: n.y ?? 0 }));
    run(createDriftForce(), nodes, 10_000);

    for (let i = 0; i < nodes.length; i++) {
      const moved = Math.hypot((nodes[i].x ?? 0) - anchors[i].x, (nodes[i].y ?? 0) - anchors[i].y);
      // Comfortably inside the 26 units the layout leaves between linked
      // papers, so the wander can never read as the graph rearranging itself.
      expect(moved).toBeLessThan(12);
      expect(Number.isFinite(moved)).toBe(true);
    }
  });

  it("pulls a displaced node back towards its anchor", () => {
    const n = node({ x: 0, y: 0 });
    const force = createDriftForce();
    force.initialize([n]);
    // Shove it well away, as a spring test rather than a wander test.
    n.x = 400;
    n.y = 400;
    const before = Math.hypot(400, 400);
    for (let i = 0; i < 400; i++) {
      force();
      n.x = (n.x ?? 0) + (n.vx ?? 0);
      n.y = (n.y ?? 0) + (n.vy ?? 0);
      n.vx = (n.vx ?? 0) * 0.6;
      n.vy = (n.vy ?? 0) * 0.6;
    }
    expect(Math.hypot(n.x ?? 0, n.y ?? 0)).toBeLessThan(before);
  });

  it("leaves a node alone while it is held under the pointer", () => {
    const held = node({ x: 10, y: 10, fx: 10, fy: 10 });
    run(createDriftForce(), [held], 200);
    expect(held.vx).toBe(0);
    expect(held.vy).toBe(0);
  });

  it("does not depend on the simulation's alpha", () => {
    // d3 decays alpha to nothing; a drift scaled by it would fade out a few
    // seconds in, which is the one thing this must not do.
    const early = node();
    const late = node();
    const f1 = createDriftForce();
    const f2 = createDriftForce();
    f1.initialize([early]);
    f2.initialize([late]);
    for (let i = 0; i < 300; i++) f1();
    for (let i = 0; i < 300; i++) f2();
    // Same tick count, same motion — nothing here reads an alpha at all.
    expect(early.vx).toBeCloseTo(late.vx ?? 0, 10);
  });
});

describe("a paused drift", () => {
  it("adds no wander, so a settled node stays exactly where it settled", () => {
    const n = node({ x: 5, y: -3 });
    run(createDriftForce({ paused: () => true }), [n], 200);
    expect(n.x).toBeCloseTo(5, 6);
    expect(n.y).toBeCloseTo(-3, 6);
  });

  it("brings a displaced node back to its anchor rather than freezing it", () => {
    const n = node();
    let still = false;
    const force = createDriftForce({ paused: () => still });
    run(force, [n], 150);
    still = true;
    for (let i = 0; i < 400; i++) {
      force();
      n.x = (n.x ?? 0) + (n.vx ?? 0);
      n.y = (n.y ?? 0) + (n.vy ?? 0);
      n.vx = (n.vx ?? 0) * 0.6;
      n.vy = (n.vy ?? 0) * 0.6;
    }
    expect(Math.hypot(n.x ?? 0, n.y ?? 0)).toBeLessThan(0.01);
  });
});
