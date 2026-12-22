// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
import remarkMath from "remark-math";
import { normalizeMathDelimiters } from "./mathDelimiters";

// Rendered without KaTeX: remark-math marks math as `math-inline` code.
const render = (md: string) => renderToStaticMarkup(
  <ReactMarkdown remarkPlugins={[remarkGfm, remarkMath]}>{normalizeMathDelimiters(md)}</ReactMarkdown>,
);

describe("normalizeMathDelimiters with remark-math", () => {
  it("renders currency as text", () => {
    const html = render("A basic kit costs $500 and a full setup under $1000.");
    expect(html).not.toContain("math-inline");
    expect(html).toBe("<p>A basic kit costs $500 and a full setup under $1000.</p>");
  });

  it("renders prices in a table as text", () => {
    const html = render("| Plan | Price |\n| --- | --- |\n| Basic | $5 |\n| Pro | $10 |");
    expect(html).not.toContain("math-inline");
    expect(html).toContain("<td>$5</td>");
    expect(html).toContain("<td>$10</td>");
  });

  it("still renders math", () => {
    const html = render("Sorting takes $O(n \\log n)$, at $5 per run, for $x_i$.");
    expect(html.match(/math-inline/g)).toHaveLength(2);
    expect(html).toContain("O(n \\log n)");
    expect(html).toContain("$5 per run");
  });
});
