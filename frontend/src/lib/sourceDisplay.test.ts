import { describe, expect, it } from "vitest";
import { displayTitle, formatPages, passagePreview } from "./sourceDisplay";

describe("displayTitle", () => {
  it("drops trademark marks", () => {
    expect(displayTitle("Intel® Trust Domain Extensions (Intel® TDX) Module")).toBe("Intel Trust Domain Extensions (Intel TDX) Module");
    expect(displayTitle("Xeon™ Scalable")).toBe("Xeon Scalable");
    expect(displayTitle("Intel(R) SGX")).toBe("Intel SGX");
  });
  it("leaves ordinary titles alone", () => {
    expect(displayTitle("Attention Is All You Need")).toBe("Attention Is All You Need");
    expect(displayTitle("(R)evolution of things")).toBe("(R)evolution of things");
    expect(displayTitle(undefined)).toBe("");
  });
});

describe("formatPages", () => {
  it("names one page, a few pages, or a few and a count", () => {
    expect(formatPages([152])).toBe("p. 152");
    expect(formatPages([152, 160])).toBe("pp. 152, 160");
    expect(formatPages([152, 160, 171, 3, 9, 40, 41, 42])).toBe("pp. 152, 160, 171 +5");
    expect(formatPages([])).toBe("");
  });
});

describe("passagePreview", () => {
  it("collapses whitespace and markup", () => {
    expect(passagePreview("## Intro\n\n**TDX**  uses   SEAM")).toBe("Intro TDX uses SEAM");
  });
  it("cuts long text at a word", () => {
    const out = passagePreview("word ".repeat(100), 30);
    expect(out.endsWith("…")).toBe(true);
    expect(out.length).toBeLessThanOrEqual(31);
  });
});
