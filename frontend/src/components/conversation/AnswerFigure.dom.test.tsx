// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderCitedAnswer, renderMarkdownAnswer } from "./AnswerRenderer";
import { buildMarkdownExport, parseCitationsFromCitedAnswer } from "../../utils/citationHelpers";
import { FigureImageContext, captionHighlight, captionRoom, captionText, figureSize, sharedFigureUrl, splitAtFigures } from "../../lib/figures";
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

  it("puts the figures of one part in a row", () => {
    const table: Source = { ...sources[1], figure: { ...sources[1].figure!, key: "table-1", kind: "table", label: "Table 1" } };
    const el = mount(renderMarkdownAnswer("First.\n\n{fig:2,3}\n\nSecond", "", [...sources, table], new Map(), () => {}));
    const row = el.querySelector(".structured-answer > .answer-figures")!;
    expect([...row.children].map((c) => c.querySelector("strong")!.textContent)).toEqual(["Figure 2", "Table 1"]);
  });

  it("shows every copy of a figure an answer has twice", () => {
    const src: Source[] = [sources[0], { ...sources[1], figure: { ...sources[1].figure!, key: "figure-9" } }];
    const el = mount(renderMarkdownAnswer("First.\n\n{fig:2}\n\nSecond.\n\n{fig:2}", "", src, new Map(), () => {}));
    for (const img of el.querySelectorAll("img")) act(() => void img.dispatchEvent(new Event("load")));
    expect(el.querySelectorAll(".answer-figure--paper")).toHaveLength(2);
  });

  it("lets the reader switch a figure between light and dark, and keeps it", () => {
    const el = mount(render(answer));
    const figure = () => el.querySelector(".answer-figure")!;
    expect(figure().className).toContain("--unread");
    expect(el.querySelector(".answer-figure__ground")).toBeNull();
    // No pixels to read here, so it keeps its paper.
    act(() => void el.querySelector("img")!.dispatchEvent(new Event("load")));
    expect(figure().className).toContain("--paper");
    act(() => el.querySelector<HTMLButtonElement>(".answer-figure__ground")!.click());
    expect(figure().className).toContain("--dark");
    // The same figure drawn anew, as when a stream ends.
    act(() => root!.render(<div key="new">{render(answer)}</div>));
    expect(figure().className).toContain("--dark");
    expect(el.querySelector(".answer-figure__ground")!.textContent).toBe("Light version");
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
    expect(splitAtFigures("a\n\n{fig:1,2}\n\nb\n\n{fig:3}")).toEqual([{ text: "a" }, { figures: [1, 2] }, { text: "\n\nb" }, { figures: [3] }]);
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

describe("figureSize", () => {
  const size = (kind: "figure" | "table", width: number, height: number) => figureSize({ kind, width, height })!;
  it("shows an item near its printed size", () => {
    expect(size("figure", 1000, 500).width).toBe(580);
    expect(size("figure", 400, 300).width).toBe(232);
  });
  it("keeps a tall one from filling the screen, but legible", () => {
    const tall = size("figure", 700, 1000);
    expect(tall.width).toBe(315); // the least it may shrink to
    expect(size("figure", 900, 800).width).toBe(468); // 416 high
  });
  it("lets tables and strips scroll rather than shrink to nothing", () => {
    expect(size("table", 1200, 400).least).toBe(396);
    expect(size("figure", 1200, 150).least).toBe(396);
    expect(size("figure", 1200, 800).least).toBe(0);
  });
  it("asks for more room beside a low image for a long caption", () => {
    const tall = { width: 628, height: 912 }, low = { width: 1000, height: 500 };
    expect(captionRoom(50, size("figure", 628, 912), tall)).toBe(184);
    expect(captionRoom(400, size("figure", 1000, 500), low)).toBe(214);
    expect(captionRoom(400, size("table", 1000, 100), { width: 1000, height: 100 })).toBeGreaterThan(1000);
  });
  it("is null for an unknown size", () => {
    expect(figureSize({ kind: "figure", width: 0, height: 0 })).toBeNull();
  });
  it("shrinks items to one scale to stand side by side", () => {
    expect(size("table", 500, 300).paired).toBe(210);
    expect(size("figure", 1000, 500).paired).toBe(420);
  });
});
