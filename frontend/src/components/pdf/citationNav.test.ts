import { describe, expect, it } from "vitest";
import { bandInView, citationNavKey, pageInView } from "./citationNav";

describe("citationNavKey", () => {
  it("changes with the quote, the page and the request", () => {
    const base = citationNavKey("a quote", 3, 1);
    expect(citationNavKey(" a quote ", 3, 1)).toBe(base);
    expect(citationNavKey("another quote", 3, 1)).not.toBe(base);
    expect(citationNavKey("a quote", 4, 1)).not.toBe(base);
    expect(citationNavKey("a quote", 3, 2)).not.toBe(base);
  });
});

describe("bandInView", () => {
  it("holds a passage wholly on screen, with a pixel or two of slack", () => {
    expect(bandInView(100, 200, 700)).toBe(true);
    expect(bandInView(-1, 699, 700)).toBe(true);
    expect(bandInView(-20, 100, 700)).toBe(false);
    expect(bandInView(650, 720, 700)).toBe(false);
  });
});

describe("pageInView", () => {
  it("is the page across the middle of the screen", () => {
    expect(pageInView(-300, 500, 700)).toBe(true);
    expect(pageInView(400, 1200, 700)).toBe(false);
    expect(pageInView(-900, 100, 700)).toBe(false);
  });
});
