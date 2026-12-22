import { describe, expect, it } from "vitest";
import { normalizeMathDelimiters, splitFencedCode } from "./mathDelimiters";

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

describe("normalizeMathDelimiters: single-dollar math (Pandoc's rule)", () => {
  const n = normalizeMathDelimiters;

  it.each([
    "the index $x_i$ of each item",
    "runs in $O(n \\log n)$ time",
    "there are $2^n$ subsets",
    "with $\\alpha = 0.5$ as the rate",
    "both $a$ and $b + c$ are positive",
    "$x$ starts the line",
    "the line ends with $y$",
    "$z$",
    "the $n$-th term",
    "$\\{a, b\\}$ is a set",
  ])("keeps math: %s", (md) => {
    expect(n(md)).toBe(md);
  });

  it.each([
    ["$500", "\\$500"],
    ["$500 and $1000", "\\$500 and \\$1000"],
    ["costs $500 and a full setup under $1000", "costs \\$500 and a full setup under \\$1000"],
    ["between $5 and $10 per hour", "between \\$5 and \\$10 per hour"],
    ["$1.2M", "\\$1.2M"],
    ["US$300", "US\\$300"],
    ["US$300 and US$400", "US\\$300 and US\\$400"],
    ["it costs $40.", "it costs \\$40."],
    ["$500-$1000", "\\$500-\\$1000"],
    ["($20,000 and $30,000)", "(\\$20,000 and \\$30,000)"],
    ["about 500$ a month", "about 500\\$ a month"],
    ["a lone $ sign", "a lone \\$ sign"],
  ])("escapes currency: %s", (md, want) => {
    expect(n(md)).toBe(want);
  });

  it("escapes prices in table cells", () => {
    const md = "| Plan | Price |\n| --- | --- |\n| Basic | $5 |\n| Pro | $10 |";
    expect(n(md)).toBe("| Plan | Price |\n| --- | --- |\n| Basic | \\$5 |\n| Pro | \\$10 |");
  });

  it("keeps math next to currency", () => {
    expect(n("costs $5 per $x$ units")).toBe("costs \\$5 per $x$ units");
    expect(n("$x$ costs $5")).toBe("$x$ costs \\$5");
  });

  it("does not pair dollars across a blank line", () => {
    expect(n("costs $5\n\nand y$ there")).toBe("costs \\$5\n\nand y\\$ there");
  });

  it("pairs math across a single line break", () => {
    expect(n("where $a +\nb$ holds")).toBe("where $a +\nb$ holds");
  });

  it("leaves display math alone", () => {
    const md = "the loss\n$$\nL = \\sum_i x_i\n$$\nand $$y^2$$ inline";
    expect(n(md)).toBe(md);
  });

  it("leaves escaped dollars alone", () => {
    expect(n("a price of \\$500 and \\$1000")).toBe("a price of \\$500 and \\$1000");
  });

  it("leaves code alone", () => {
    expect(n("run `echo $HOME` for $5")).toBe("run `echo $HOME` for \\$5");
    expect(n("```sh\necho $PATH $1\n```\nthen $5")).toBe("```sh\necho $PATH $1\n```\nthen \\$5");
    // An unclosed fence, as an answer streams in, is code to the end.
    expect(n("then\n```js\nconst s = `$5 and $6`;")).toBe("then\n```js\nconst s = `$5 and $6`;");
  });

  it("leaves citation markers as written", () => {
    expect(n("it costs $5 [^1|priced at $5 and $6] today")).toBe("it costs \\$5 [^1|priced at $5 and $6] today");
  });

  it("makes rewritten LaTeX delimiters valid math", () => {
    expect(n("\\( x \\)2 and \\(5\\)")).toBe("$x$2 and $5$");
  });
});

describe("splitFencedCode", () => {
  const F = "```";
  it("cuts prose and fenced blocks apart and joins back to the input", () => {
    const md = `Intro {cite:0}\n\n${F}mermaid\nA[x] --> B\n${F}\n\nAfter.`;
    const segs = splitFencedCode(md);
    expect(segs.map((s) => s.fenced)).toEqual([false, true, false]);
    expect(segs[1].text).toBe(`${F}mermaid\nA[x] --> B\n${F}`);
    expect(segs.map((s) => s.text).join("")).toBe(md);
  });

  it("runs an unclosed fence to the end, as while an answer streams in", () => {
    const segs = splitFencedCode(`Text\n~~~\ncode`);
    expect(segs).toEqual([{ text: "Text\n", fenced: false }, { text: "~~~\ncode", fenced: true }]);
  });

  it("does not take a code span or a fence in mid-line for a block", () => {
    expect(splitFencedCode("Use `a` and x ```b``` here.")).toEqual([{ text: "Use `a` and x ```b``` here.", fenced: false }]);
  });

  it("closes a fence only with a run as long, of the same character", () => {
    const md = `${F}${F[0]}\nx\n${F}\ny\n${F}${F[0]}\nafter`;
    const segs = splitFencedCode(md);
    expect(segs[0]).toEqual({ text: `${F}\`\nx\n${F}\ny\n${F}\``, fenced: true });
    expect(segs[1]).toEqual({ text: "\nafter", fenced: false });
  });
});
