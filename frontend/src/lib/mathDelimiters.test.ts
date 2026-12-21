import { describe, expect, it } from "vitest";
import { normalizeMathDelimiters } from "./mathDelimiters";

describe("normalizeMathDelimiters", () => {
  it("rewrites inline \\( \\) math to $ $", () => {
    expect(normalizeMathDelimiters("a threshold (\\(\\tau = 0.2\\)) is used")).toBe("a threshold ($\\tau = 0.2$) is used");
  });

  it("rewrites display \\[ \\] math to $$ $$", () => {
    expect(normalizeMathDelimiters("loss:\n\\[ L = \\sum_i x_i \\]\nend")).toBe("loss:\n$$L = \\sum_i x_i$$\nend");
  });

  it("leaves $ math and plain text alone", () => {
    const md = "with $\\alpha$ and $$x^2$$, a (parenthesis) and [brackets]";
    expect(normalizeMathDelimiters(md)).toBe(md);
  });

  it("leaves code alone", () => {
    const md = "run `f(\\(x\\))` then\n```\n\\(y\\)\n```\nand \\(z\\)";
    expect(normalizeMathDelimiters(md)).toBe("run `f(\\(x\\))` then\n```\n\\(y\\)\n```\nand $z$");
  });
});
