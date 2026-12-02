import { describe, expect, it } from "vitest";
import {
  YEAR_SPACING,
  collectionCentres,
  createTargetForce,
  yearAxis,
  yearTicks,
} from "./graphLayout";

describe("createTargetForce", () => {
  it("pulls a node towards its target on the axes the target names", () => {
    const n = { id: "a", x: 0, y: 0, vx: 0, vy: 0 };
    const force = createTargetForce<typeof n>(() => ({ x: 100 }), 0.5);
    force.initialize([n]);
    force(1);
    expect(n.vx).toBe(50);
    expect(n.vy).toBe(0);
  });

  it("leaves a node it has no target for to its links", () => {
    const n = { x: 3, y: 4, vx: 1, vy: 1 };
    const force = createTargetForce<typeof n>(() => null);
    force.initialize([n]);
    force(1);
    expect(n).toEqual({ x: 3, y: 4, vx: 1, vy: 1 });
  });

  it("fades with the simulation, so the layout can settle", () => {
    const n = { x: 0, y: 0, vx: 0, vy: 0 };
    const force = createTargetForce<typeof n>(() => ({ x: 100, y: 100 }), 0.5);
    force.initialize([n]);
    force(0);
    expect(n.vx).toBe(0);
  });
});

describe("yearAxis", () => {
  it("centres the span and spaces years evenly", () => {
    const axis = yearAxis([2018, 2020, 2022])!;
    expect(axis.x(2020)).toBe(0);
    expect(axis.x(2022) - axis.x(2021)).toBe(YEAR_SPACING);
  });

  it("holds one old classic at the left edge instead of stretching for it", () => {
    const axis = yearAxis([1950, 2019, 2024])!;
    expect(axis.min).toBe(1984);
    expect(axis.x(1950)).toBe(axis.x(1984));
  });

  it("has nothing to say about a library with no years", () => {
    expect(yearAxis([])).toBeNull();
  });
});

describe("yearTicks", () => {
  it("marks every year on a short axis and every fifth on a long one", () => {
    expect(yearTicks(yearAxis([2020, 2023])!)).toEqual([2020, 2021, 2022, 2023]);
    expect(yearTicks(yearAxis([1998, 2024])!)).toEqual([2000, 2005, 2010, 2015, 2020]);
  });
});

describe("collectionCentres", () => {
  it("seats only the collections that have papers, apart from each other", () => {
    const centres = collectionCentres(["A", "Empty", "B", "C"], new Map([["A", 9], ["B", 4], ["C", 1]]));
    expect([...centres.keys()]).toEqual(["A", "B", "C"]);
    const [a, b] = [centres.get("A")!, centres.get("B")!];
    expect(Math.hypot(a.x! - b.x!, a.y! - b.y!)).toBeGreaterThan(140);
  });

  it("puts a lone collection in the middle", () => {
    expect(collectionCentres(["A"], new Map([["A", 3]])).get("A")).toEqual({ x: 0, y: 0 });
  });
});
