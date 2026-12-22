import { describe, it, expect, vi } from "vitest";
import { findMatchingItemIndices, findMatchingItemRanges, textFromItemRanges } from "./textMatching";

const items = [
  { str: "Validation (Stage 2). During this stage, we ran the Browser-" },
  { str: "Use agent with GPT-4o and Gemini-2.0-Flash as underlying mod-" },
  { str: "els (chosen uniformly at random per trial) and used GPT-5 as the" },
  { str: "judge LLM. The threshold calibration for successful" },
  { str: "s" },
  { str: "i" },
  { str: "involved 100" },
  { str: "uniformly sampled execution traces labeled by two independent" },
  { str: "security experts." },
];

const slice = (idx: number, ranges: Map<number, readonly [number, number]>) => {
  const r = ranges.get(idx)!;
  return items[idx].str.slice(r[0], r[1]);
};

describe("findMatchingItemRanges", () => {
  it("resolves a selection to the characters the reader chose, across lines", () => {
    const text = "random per trial) and used GPT-5 as the\njudge LLM. The threshold calibration for successful s\ni involved 100\nuniformly sampled execu";
    const ranges = findMatchingItemRanges(items, text);
    expect([...ranges.keys()]).toEqual([2, 3, 4, 5, 6, 7]);
    expect(slice(2, ranges)).toBe("random per trial) and used GPT-5 as the");
    expect(slice(3, ranges)).toBe(items[3].str);
    expect(slice(7, ranges)).toBe("uniformly sampled execu");
  });

  it("keeps punctuation the selection starts or ends on", () => {
    const ranges = findMatchingItemRanges(items, "(chosen uniformly at random per trial)");
    expect(slice(2, ranges)).toBe("(chosen uniformly at random per trial)");
  });

  it("stays inside a single line", () => {
    const ranges = findMatchingItemRanges(items, "threshold calibration");
    expect([...ranges.keys()]).toEqual([3]);
    expect(slice(3, ranges)).toBe("threshold calibration");
  });

  it("uses context to pick the right occurrence of a repeated phrase", () => {
    const ranges = findMatchingItemRanges(items, "uniformly", { contextBefore: "judge LLM. The threshold calibration for successful s i involved 100 " });
    expect([...ranges.keys()]).toEqual([7]);
    expect(slice(7, ranges)).toBe("uniformly");
  });

  it("joins a word hyphenated across a line break", () => {
    const ranges = findMatchingItemRanges(items, "underlying models");
    expect(slice(1, ranges)).toBe("underlying mod-");
    expect(slice(2, ranges)).toBe("els");
  });

  it("agrees with the item-index view", () => {
    const text = "GPT-5 as the judge LLM";
    expect([...findMatchingItemIndices(items, text)]).toEqual([...findMatchingItemRanges(items, text).keys()]);
  });
});

describe("textFromItemRanges", () => {
  const item = (str: string, x: number, y = 100, width = str.length * 5, extra: Record<string, unknown> = {}) =>
    ({ str, transform: [10, 0, 0, 10, x, y], width, height: 10, ...extra });

  it("restores a space between runs that are visibly apart", () => {
    const items = [item("quick", 0), item("brown", 40)];
    const ranges = findMatchingItemRanges(items, "quick brown");
    expect(textFromItemRanges(items, ranges)).toBe("quick brown");
  });

  it("does not split runs that touch", () => {
    const items = [item("exam", 0), item("ple", 20)];
    const ranges = findMatchingItemRanges(items, "example");
    expect(textFromItemRanges(items, ranges)).toBe("example");
  });

  it("joins a word hyphenated across lines and spaces other line breaks", () => {
    const items = [item("inter-", 0, 100, 30, { hasEOL: true }), item("national trade", 0, 88)];
    const ranges = findMatchingItemRanges(items, "international trade");
    expect(textFromItemRanges(items, ranges)).toBe("international trade");
    const items2 = [item("end of line", 0, 100, 55, { hasEOL: true }), item("Next one", 0, 88)];
    const ranges2 = findMatchingItemRanges(items2, "end of line Next one");
    expect(textFromItemRanges(items2, ranges2)).toBe("end of line Next one");
  });
});

describe("findMatchingItemRanges on a crafted long text run", () => {
  it("maps a match inside one long item back to its characters without rereading it per character", () => {
    const filler = "Ab, cd. ".repeat(20_000);
    const long = [{ str: `${filler}needle in the haystack${filler}` }, { str: "after" }];
    // The work is counted in characters read (compress() normalises each string
    // it is given), so a slow machine cannot fail this. Compressing every
    // prefix in turn, as it once did, reads the run tens of thousands of times
    // over, and stops here at a hundred.
    const budget = 100 * long[0].str.length;
    let read = 0;
    const normalize = String.prototype.normalize;
    const spy = vi.spyOn(String.prototype, "normalize").mockImplementation(function (this: string, form?: string) {
      read += this.length;
      if (read > budget) throw new Error(`read more than ${budget} characters`);
      return normalize.call(this, form);
    });
    let ranges: ReturnType<typeof findMatchingItemRanges>;
    try {
      ranges = findMatchingItemRanges(long, "needle in the haystack");
    } finally {
      spy.mockRestore();
    }
    expect(read).toBeGreaterThan(0);
    const r = ranges.get(0)!;
    expect(long[0].str.slice(r[0], r[1])).toBe("needle in the haystack");
  });

  it("finds the same characters for punctuation, ligatures and accents", () => {
    const tricky = [{ str: "(e\u0301tude) — the ﬁnal re-sult, ok." }, { str: "next" }];
    const ranges = findMatchingItemRanges(tricky, "étude) — the final re-sult");
    const r = ranges.get(0)!;
    expect(tricky[0].str.slice(r[0], r[1])).toBe("e\u0301tude) — the ﬁnal re-sult");
  });
});
