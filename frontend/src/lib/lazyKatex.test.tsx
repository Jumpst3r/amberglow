// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import ReactMarkdown from "react-markdown";
import remarkMath from "remark-math";
import { loadKatex, rehypeKatexLazy } from "./lazyKatex";

const render = (md: string) => renderToStaticMarkup(
  <ReactMarkdown remarkPlugins={[remarkMath]} rehypePlugins={[rehypeKatexLazy]}>{md}</ReactMarkdown>,
);

describe("lazy KaTeX", () => {
  it("leaves math as source until KaTeX loads, then renders it", async () => {
    const before = render("Energy is $E = mc^2$.");
    expect(before).not.toContain('class="katex"');
    expect(before).toContain("E = mc^2");

    await loadKatex();
    expect(render("Energy is $E = mc^2$.")).toContain('class="katex"');
  });

  it("renders text without math unchanged", () => {
    expect(render("No formulas here.")).toBe("<p>No formulas here.</p>");
  });
});
