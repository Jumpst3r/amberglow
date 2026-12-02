import { describe, expect, it } from "vitest";
import { dominantPhase, exclusivePhases, waterfall } from "./latency";

const timings = { rewrite: 400, search: 300, rerank: 200, generating: 5000, critique: 3000, warming: 2500, first_text: 4200, total: 6500 };

describe("exclusivePhases", () => {
  it("splits critique out of generation and adds up to the total", () => {
    const p = exclusivePhases(timings);
    expect(p).toEqual({ rewrite: 400, search: 300, rerank: 200, generate: 2000, critique: 3000, other: 600 });
    expect(Object.values(p).reduce((a, b) => a + b, 0)).toBe(6500);
  });
});

describe("waterfall", () => {
  it("places stages at their recorded offsets", () => {
    const { bars, exact } = waterfall(timings, { warming: 1500, rewrite: 10, search: 420, rerank: 730, generating: 1400, critique: 3400 });
    expect(exact).toBe(true);
    expect(bars.map((b) => [b.key, b.start])).toEqual([
      ["warming", 1500],
      ["rewrite", 10],
      ["search", 420],
      ["rerank", 730],
      ["generating", 1400],
      ["critique", 3400],
    ]);
  });

  it("lays older answers end to end, critique at the end of generation, without warm-up", () => {
    const { bars, exact } = waterfall(timings);
    expect(exact).toBe(false);
    expect(bars.map((b) => [b.key, b.start])).toEqual([
      ["rewrite", 0],
      ["search", 400],
      ["rerank", 700],
      ["generating", 900],
      ["critique", 2900],
    ]);
  });
});

describe("dominantPhase", () => {
  it("names the longest exclusive phase", () => {
    expect(dominantPhase(timings)?.key).toBe("critique");
  });
});
