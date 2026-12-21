import { describe, expect, it } from "vitest";
import { clampCenter } from "./useFloatingAnchor";

describe("clampCenter", () => {
  it("centres on the anchor when there is room", () => {
    expect(clampCenter(600, 200, 1200)).toBe(600);
  });

  it("keeps the surface inside the viewport", () => {
    expect(clampCenter(20, 200, 1200)).toBe(110);
    expect(clampCenter(1190, 200, 1200)).toBe(1090);
  });

  it("keeps the surface inside its pane, not just the viewport", () => {
    // A side pane from 700 to 1200; a selection near its left edge.
    const pane = { left: 700, right: 1200 };
    expect(clampCenter(720, 300, 1200, pane)).toBe(860);
    expect(clampCenter(1180, 300, 1200, pane)).toBe(1040);
  });

  it("uses the pane's full width when the surface only just fits", () => {
    const pane = { left: 900, right: 1210 };
    expect(clampCenter(910, 300, 1220, pane)).toBe(1055);
  });

  it("lets go of a pane too narrow for the surface", () => {
    const pane = { left: 900, right: 1100 };
    expect(clampCenter(950, 300, 1200, pane)).toBe(950);
  });
});
