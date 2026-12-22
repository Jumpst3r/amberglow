import { describe, expect, it } from "vitest";
import { splitMath } from "./mathDelimiters";
import { prepareSourceText, sourceTextPlain } from "./sourceText";

const plain = (t: string) => sourceTextPlain(prepareSourceText(t));
const NBSP = "\u00a0";

describe("splitMath (plain text)", () => {
  it("splits text and formulas", () => {
    expect(splitMath("a speedup of $20 \\sim 30\\%$ in $O(m+n \\log n)$ time")).toEqual([
      { kind: "text", text: "a speedup of " },
      { kind: "math", tex: "20 \\sim 30\\%", display: false },
      { kind: "text", text: " in " },
      { kind: "math", tex: "O(m+n \\log n)", display: false },
      { kind: "text", text: " time" },
    ]);
  });

  it("reads LaTeX delimiters and display math", () => {
    expect(splitMath("\\(x\\) and \\[y\\] and $$z$$")).toEqual([
      { kind: "math", tex: "x", display: false },
      { kind: "text", text: " and " },
      { kind: "math", tex: "y", display: true },
      { kind: "text", text: " and " },
      { kind: "math", tex: "z", display: true },
    ]);
  });

  it("keeps currency as text", () => {
    expect(splitMath("costs $5 and $10, or US$300")).toEqual([{ kind: "text", text: "costs $5 and $10, or US$300" }]);
  });

  it("has no code spans or citation markers: backticks and brackets are text", () => {
    expect(splitMath("`a` $x$ [^1] $y$")).toEqual([
      { kind: "text", text: "`a` " },
      { kind: "math", tex: "x", display: false },
      { kind: "text", text: " [^1] " },
      { kind: "math", tex: "y", display: false },
    ]);
  });

  it("leaves escapes in the text", () => {
    expect(splitMath("\\$5 \\% done")).toEqual([{ kind: "text", text: "\\$5 \\% done" }]);
  });
});

describe("prepareSourceText: LaTeX outside math", () => {
  it.each([
    ["we \\emph{propose} a method", "we propose a method"],
    ["\\textit{a} and \\textbf{b} and \\texttt{c}", "a and b and c"],
    ["a {\\em new} idea and {\\bf bold}", "a new idea and bold"],
    ["\\emph{nested {braces} kept}", "nested {braces} kept"],
    ["the set {0, 1}", "the set {0, 1}"],
    ["20\\% better \\& faster, var\\_name, \\#1, \\$5", "20% better & faster, var_name, #1, $5"],
    ["Fig.~3 and et~al.", `Fig.${NBSP}3 and et${NBSP}al.`],
    ["about ~10 ms", "about ~10 ms"],
    ["see https://example.org/~user/a--b", "see https://example.org/~user/a--b"],
    ["pages 3--5, Kullback--Leibler", "pages 3\u20135, Kullback\u2013Leibler"],
    ["a result---surprising", "a result\u2014surprising"],
    ["run it with --verbose", "run it with --verbose"],
    ["a --> b", "a --> b"],
    ["run `a--b` now", "run `a--b` now"],
    ["the ``best'' case", "the \u201cbest\u201d case"],
    ["an unknown \\command stays", "an unknown \\command stays"],
  ])("%s", (input, expected) => {
    expect(plain(input)).toBe(expected);
  });

  it("never touches math", () => {
    const segs = prepareSourceText("a~b $\\textbf{x} -- y~z$ \\emph{w}");
    expect(segs).toEqual([
      { kind: "text", text: `a${NBSP}b ` },
      { kind: "math", tex: "\\textbf{x} -- y~z", display: false },
      { kind: "text", text: " w" },
    ]);
  });

  it("unwraps a command whose braces hold a formula", () => {
    expect(prepareSourceText("\\emph{for $n$ items} end")).toEqual([
      { kind: "text", text: "for " },
      { kind: "math", tex: "n", display: false },
      { kind: "text", text: " items end" },
    ]);
  });

  it("drops an unclosed command's name and keeps its text", () => {
    expect(plain("\\emph{cut off")).toBe("cut off");
  });
});
