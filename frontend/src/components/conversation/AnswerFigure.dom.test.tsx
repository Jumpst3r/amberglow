// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderCitedAnswer, renderMarkdownAnswer } from "./AnswerRenderer";
import { buildMarkdownExport, parseCitationsFromCitedAnswer } from "../../utils/citationHelpers";
import { FigureImageContext, captionHighlight, captionText, sharedFigureUrl, splitAtFigures } from "../../lib/figures";
import type { CitedAnswer, Source } from "../../types/conversation";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

function mount(node: ReactNode) {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  act(() => root!.render(node));
  return host;
}

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
});

const sources: Source[] = [
  { doc_id: "d1", file_name: "a.pdf", page: 3, text: "Gulls glide.", score: 1, description: "On Gulls" },
  {
    doc_id: "d1", file_name: "a.pdf", page: 5, text: "Figure 2: The glide path.", score: 0, description: "On Gulls",
    figure: { key: "figure-2", kind: "figure", label: "Figure 2", caption: "Figure 2: The glide path.", width: 800, height: 400 },
  },
];

const answer: CitedAnswer = {
  tldr: "",
  parts: [
    { markdown: "First {cite:0}.", references: [{ source_index: 1, quote: "Gulls glide." }], figures: [2] },
    { markdown: "Second {cite:0}.", references: [{ source_index: 1, quote: "Gulls glide." }] },
  ],
};

const render = (a: CitedAnswer, onClick = () => {}) =>
  renderCitedAnswer(a, sources, parseCitationsFromCitedAnswer(a).displayNumberMap, onClick);

describe("figures in an answer", () => {
  it("draws a part's figure below it, before the next part", () => {
    const el = mount(render(answer));
    const children = [...el.querySelector(".structured-answer")!.children].map((c) => c.tagName);
    expect(children).toEqual(["P", "FIGURE", "P"]);
    const img = el.querySelector("img")!;
    expect(img.getAttribute("src")).toBe("/api/documents/d1/figures/figure-2");
    expect(img.getAttribute("width")).toBe("800");
    expect(el.querySelector("figcaption")!.textContent).toContain("Figure 2 The glide path.");
    expect(el.querySelector("figcaption")!.textContent).toContain("On Gulls");
  });

  it("opens the PDF at the figure", () => {
    const onClick = vi.fn();
    const el = mount(render(answer, onClick));
    act(() => el.querySelector<HTMLButtonElement>(".answer-figure__image")!.click());
    expect(onClick).toHaveBeenCalledWith(1, "Figure 2: The glide path.", 5);
  });

  it("loads the images of a shared conversation through its link", () => {
    const el = mount(<FigureImageContext.Provider value={sharedFigureUrl("tok")}>{render(answer)}</FigureImageContext.Provider>);
    expect(el.querySelector("img")!.getAttribute("src")).toBe("/api/share/conversation/tok/figure/d1/figure-2");
  });

  it("leaves out numbers that are no figure, and the text stays one document", () => {
    const el = mount(render({ ...answer, parts: [{ ...answer.parts[0], figures: [1, 9] }, answer.parts[1]] }));
    expect(el.querySelector("figure")).toBeNull();
    expect(el.querySelectorAll("p")).toHaveLength(2);
  });

  it("says so when the image cannot be loaded, and keeps the caption", () => {
    const el = mount(render(answer));
    act(() => { el.querySelector("img")!.dispatchEvent(new Event("error")); });
    expect(el.querySelector("img")).toBeNull();
    expect(el.textContent).toContain("could not be loaded");
    expect(el.textContent).toContain("The glide path.");
  });

  it("draws the figures of an answer still being written", () => {
    const el = mount(renderMarkdownAnswer("First.\n\n{fig:2}\n\nSecond", "", sources, new Map(), () => {}, true));
    const children = [...el.querySelector(".structured-answer")!.children].map((c) => c.tagName);
    expect(children).toEqual(["P", "FIGURE", "P"]);
    expect(el.textContent).not.toContain("{fig");
  });

  it("exports a figure as its label, paper, page and caption", () => {
    const { citedItems } = parseCitationsFromCitedAnswer(answer);
    const md = buildMarkdownExport({ id: "c", query: "q", sources }, "cited", null, citedItems, [], answer);
    expect(md).toContain("> **Figure 2** (On Gulls, p. 5): The glide path.");
  });
});

describe("splitAtFigures", () => {
  it("takes only blocks of their own", () => {
    expect(splitAtFigures("a {fig:1} b")).toEqual([{ text: "a {fig:1} b" }]);
    expect(splitAtFigures("a\n\n{fig:1}\n\n{fig:2}\n\nb")).toEqual([{ text: "a" }, { figure: 1 }, { figure: 2 }, { text: "\n\nb" }]);
    expect(splitAtFigures("")).toEqual([{ text: "" }]);
  });
});

describe("captions", () => {
  it("sets the label apart", () => {
    expect(captionText({ label: "Table 1", caption: "Table 1. Results." })).toBe("Results.");
    expect(captionText({ label: "Table 1", caption: "Results." })).toBe("Results.");
  });
  it("cuts a long caption at a word for the PDF highlight", () => {
    const cut = captionHighlight("word ".repeat(100));
    expect(cut.length).toBeLessThanOrEqual(200);
    expect(cut.endsWith("word")).toBe(true);
  });
});
