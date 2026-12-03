import { describe, expect, it } from "vitest";
import { hitRadii, type HitPoint } from "./graphHitArea";

describe("hitRadii", () => {
  it("gives a lone paper the full pad", () => {
    const r = hitRadii([{ id: "a", x: 0, y: 0, r: 4 }], 5, 1);
    expect(r.get("a")).toBe(9);
  });

  it("splits the gap between close papers instead of letting one cover the other", () => {
    // 10px apart: padded, each target (9px) would reach over the other's dot.
    const r = hitRadii([
      { id: "a", x: 0, y: 0, r: 4 },
      { id: "b", x: 10, y: 0, r: 4 },
    ], 5, 1);
    expect(r.get("a")).toBe(5);
    expect(r.get("b")).toBe(5);
  });

  it("keeps every visible dot inside its own target, and targets apart", () => {
    const pts: HitPoint[] = [
      { id: "big", x: 0, y: 0, r: 6.5 },
      { id: "small", x: 12, y: 0, r: 3 },
      { id: "mid", x: 0, y: 14, r: 4.5 },
    ];
    const r = hitRadii(pts, 5, 1);
    for (const p of pts) expect(r.get(p.id)!).toBeGreaterThanOrEqual(p.r);
    for (const p of pts) {
      for (const q of pts) {
        if (p === q) continue;
        const d = Math.hypot(p.x - q.x, p.y - q.y);
        expect(r.get(p.id)! + r.get(q.id)!).toBeLessThanOrEqual(d + 1e-9);
      }
    }
  });

  it("works in graph units at any zoom", () => {
    // 10 graph units apart at zoom 2 is 20px: room for both full pads (9px each).
    const r = hitRadii([
      { id: "a", x: 0, y: 0, r: 4 },
      { id: "b", x: 10, y: 0, r: 4 },
    ], 5, 2);
    expect(r.get("a")).toBe(4.5);
    // Zoomed out to 0.5 the same pair is 5px apart: half each.
    const far = hitRadii([
      { id: "a", x: 0, y: 0, r: 4 },
      { id: "b", x: 10, y: 0, r: 4 },
    ], 5, 0.5);
    expect(far.get("a")).toBe(5);
  });

  it("finds neighbours across grid cells", () => {
    const pts: HitPoint[] = Array.from({ length: 50 }, (_, i) => ({ id: String(i), x: i * 7, y: (i % 3) * 5, r: 4 }));
    const r = hitRadii(pts, 5, 1);
    for (const p of pts) {
      for (const q of pts) {
        if (p === q) continue;
        expect(r.get(p.id)! + r.get(q.id)!).toBeLessThanOrEqual(Math.hypot(p.x - q.x, p.y - q.y) + 1e-9);
      }
    }
  });
});
