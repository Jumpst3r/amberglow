// @vitest-environment jsdom
import { afterEach, describe, expect, it } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import DocAiSummary from "./DocAiSummary";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
});

describe("DocAiSummary math", () => {
  it("sets \\( \\) and $ math as math, not as LaTeX source", () => {
    host = document.createElement("div");
    document.body.appendChild(host);
    root = createRoot(host);
    act(() => {
      root!.render(<DocAiSummary summary={"## Overview\nA threshold (\\(\\tau = 0.2\\)) filters edges with $k$ neighbours."} />);
    });
    const math = host.querySelectorAll(".math-inline, .katex");
    expect(math.length).toBe(2);
    // Until KaTeX has loaded, a formula shows its source in a math node.
    expect(math[0].textContent).toBe("\\tau = 0.2");
  });
});
