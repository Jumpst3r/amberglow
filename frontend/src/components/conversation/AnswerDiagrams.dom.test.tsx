// @vitest-environment jsdom
import { afterAll, afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";

// Mermaid itself needs a browser's SVG layout; what is tested here is that
// every path that shows model text hands it a diagram's exact source.
const mermaidMock = vi.hoisted(() => ({
  initialize: vi.fn(),
  render: vi.fn(async (id: string, code: string, host?: Element) => {
    if (code.includes("BROKEN")) throw new Error("Parse error on line 2");
    void host;
    return { svg: `<svg id="${id}" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 120 60"><text>drawn</text></svg>` };
  }),
}));
vi.mock("mermaid", () => ({ default: mermaidMock }));

import RichText from "../RichText";
import { forgetDrawnDiagrams } from "../MermaidDiagram";
import { renderCitedAnswer, renderMarkdownAnswer } from "./AnswerRenderer";
import { CompletedFollowUp } from "./FollowUpSection";
import { parseCitationsFromCitedAnswer, parseCitationsFromMarkdown } from "../../utils/citationHelpers";
import type { CitedAnswer, ConversationData, Source } from "../../types/conversation";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
// jsdom has no matchMedia; the follow-up's PDF preloading asks for one.
window.matchMedia ??= ((media: string) => ({
  matches: false, media, onchange: null,
  addEventListener: () => {}, removeEventListener: () => {}, addListener: () => {}, removeListener: () => {},
  dispatchEvent: () => false,
})) as typeof window.matchMedia;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

/** Mounts `node` and lets the lazy diagram module and its draw settle. */
async function mount(node: ReactNode) {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () => root!.render(node));
  await settle();
  return host;
}

async function settle() {
  for (let i = 0; i < 5; i++) await act(async () => { await new Promise((r) => setTimeout(r, 5)); });
}

beforeEach(() => {
  mermaidMock.render.mockClear();
  forgetDrawnDiagrams();
});

// The follow-up preloads the PDF viewer; an import still running when the file
// ends fails the whole run.
afterAll(() => vi.dynamicImportSettled());

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
});

const FENCE = "```";
const DIAGRAM = `flowchart TD
    A[Request received] --> B[Validate input]
    B --> C[Stage 2: look up cache]
    C --> D[Cache miss: query the store]
    D --> E[Merge results]
    E --> F[Write the response]
    F --> G[Log the request]
    G --> H[Return to the caller]`;

// The shape of a production answer (a follow-up that reformatted the
// previous one): citations before and after the diagram, none inside it.
const CITED_PART = `Some intro sentence. {cite:0} {cite:1}

${FENCE}mermaid
${DIAGRAM}
${FENCE}

Following paragraph with {cite:2} {cite:0}.`;

const sources: Source[] = [1, 2, 3].map((i) => ({ doc_id: `d${i}`, file_name: `p${i}.pdf`, page: 1, text: "", score: 1 }));
const refs = [{ source_index: 1, quote: "alpha" }, { source_index: 2, quote: "beta" }, { source_index: 3, quote: "gamma" }];
const citedAnswer: CitedAnswer = { tldr: "", parts: [{ markdown: CITED_PART, references: refs }] };
const markdownAnswer = CITED_PART.replace(/\{cite:(\d)\}/g, (_, n: string) => `[^${refs[+n].source_index}|${refs[+n].quote}]`);
const noop = () => {};

function drawnSources(): string[] {
  return mermaidMock.render.mock.calls.map((c) => c[1]);
}

function expectDiagram(el: HTMLElement) {
  expect(el.querySelector(".mermaid-diagram svg")).not.toBeNull();
  expect(el.querySelector("code.language-mermaid")).toBeNull();
  expect(drawnSources()).toContain(DIAGRAM);
}

describe("a mermaid block is drawn on every path that shows model text", () => {
  it("a cited answer", async () => {
    const { displayNumberMap } = parseCitationsFromCitedAnswer(citedAnswer);
    const el = await mount(renderCitedAnswer(citedAnswer, sources, displayNumberMap, noop));
    expectDiagram(el);
    expect(el.querySelectorAll("sup.citation-ref")).toHaveLength(4);
  });

  it("a markdown answer, once finished", async () => {
    const { displayNumberMap } = parseCitationsFromMarkdown(markdownAnswer);
    const el = await mount(renderMarkdownAnswer(markdownAnswer, "", sources, displayNumberMap, noop, false));
    expectDiagram(el);
  });

  it("a markdown answer still streaming shows a placeholder, then the diagram", async () => {
    const { displayNumberMap } = parseCitationsFromMarkdown(markdownAnswer);
    const el = await mount(renderMarkdownAnswer(markdownAnswer, "", sources, displayNumberMap, noop, true));
    expect(el.querySelector(".mermaid-pending")).not.toBeNull();
    expect(mermaidMock.render).not.toHaveBeenCalled();
    await act(async () => root!.render(renderMarkdownAnswer(markdownAnswer, "", sources, displayNumberMap, noop, false)));
    await settle();
    expectDiagram(el);
  });

  it("a saved follow-up", async () => {
    const fu: ConversationData = { id: "f1", query: "As a diagram?", structured_answer: JSON.stringify(citedAnswer), sources };
    const el = await mount(<CompletedFollowUp followUp={fu} activePdf={null} onCiteClick={noop} onOpenStepPaper={noop} />);
    expectDiagram(el);
  });

  it("plain model text (an answer saved without structure)", async () => {
    const el = await mount(<RichText text={`Intro.\n\n${FENCE}mermaid\n${DIAGRAM}\n${FENCE}\n`} />);
    expectDiagram(el);
  });

  it("but not inline text, which has no blocks", async () => {
    const el = await mount(<RichText inline text={`${FENCE}mermaid\n${DIAGRAM}\n${FENCE}`} />);
    expect(el.querySelector(".mermaid-diagram")).toBeNull();
    expect(mermaidMock.render).not.toHaveBeenCalled();
  });
});

describe("drawing a diagram", () => {
  it("draws in a host of its own, with a fresh id each time", async () => {
    const { displayNumberMap } = parseCitationsFromCitedAnswer(citedAnswer);
    const el = await mount(renderCitedAnswer({ tldr: "", parts: [{ markdown: `${FENCE}mermaid\nflowchart LR\n  X[one] --> Y[two]\n${FENCE}\n\n${FENCE}mermaid\nflowchart LR\n  P[three] --> Q[four]\n${FENCE}`, references: [] }] }, sources, displayNumberMap, noop));
    expect(el.querySelectorAll(".mermaid-diagram svg")).toHaveLength(2);
    const calls = mermaidMock.render.mock.calls;
    expect(new Set(calls.map((c) => c[0])).size).toBe(calls.length);
    for (const c of calls) expect((c[2] as Element | undefined)?.classList.contains("mermaid-render-host")).toBe(true);
    // The host is gone once the diagram is drawn.
    expect(document.querySelector(".mermaid-render-host")).toBeNull();
  });

  it("is not drawn again when the page re-renders", async () => {
    const { displayNumberMap } = parseCitationsFromCitedAnswer(citedAnswer);
    const answer = (active: string | null) =>
      renderCitedAnswer(citedAnswer, sources, displayNumberMap, noop, false, active ? { docId: active, page: 1, highlightText: "alpha" } : null);
    const el = await mount(answer(null));
    const svg = el.querySelector(".mermaid-diagram svg");
    expect(svg).not.toBeNull();
    const draws = mermaidMock.render.mock.calls.length;
    await act(async () => root!.render(answer("d1")));
    await settle();
    expect(mermaidMock.render.mock.calls.length).toBe(draws);
    expect(el.querySelector(".mermaid-diagram svg")).toBe(svg);
  });

  it("shows the source with a note when it cannot be drawn", async () => {
    const el = await mount(<RichText text={`${FENCE}mermaid\nflowchart TD\n  BROKEN --> X\n${FENCE}`} />);
    expect(el.querySelector(".mermaid-error__label")?.textContent).toBe("Couldn't draw this diagram");
    expect(el.querySelector(".mermaid-error__code")?.textContent).toContain("BROKEN --> X");
  });

  it("falls back to the model's own source when the repaired one fails", async () => {
    mermaidMock.render.mockImplementationOnce(async () => { throw new Error("repair broke it"); });
    const code = "flowchart TD\n  A[Retry (after timeout)] --> B[done]";
    const el = await mount(<RichText text={`${FENCE}mermaid\n${code}\n${FENCE}`} />);
    expect(drawnSources()).toEqual(['flowchart TD\n  A["Retry (after timeout)"] --> B[done]', code]);
    expect(el.querySelector(".mermaid-diagram svg")).not.toBeNull();
  });
});

describe("citation marks and fenced blocks", () => {
  it("a mark inside a diagram is left out of its source and placed on the prose", async () => {
    const part = `The handler runs in two stages.\n\n${FENCE}mermaid\nflowchart TD\n  A[Stage one {cite:0}] --> B[Stage two]\n${FENCE}`;
    const answer: CitedAnswer = { tldr: "", parts: [{ markdown: part, references: [refs[0]] }] };
    const { displayNumberMap } = parseCitationsFromCitedAnswer(answer);
    const el = await mount(renderCitedAnswer(answer, sources, displayNumberMap, noop));
    expect(drawnSources()[0]).not.toContain("sup");
    expect(drawnSources()[0]).not.toContain("cite");
    expect(el.querySelector("p sup.citation-ref")).not.toBeNull();
  });

  it("a markdown citation inside a code block is not turned into HTML", async () => {
    const md = `Run it [^1|alpha].\n\n${FENCE}\nquery [^1|alpha]\n${FENCE}`;
    const { displayNumberMap } = parseCitationsFromMarkdown(md);
    const el = await mount(renderMarkdownAnswer(md, "", sources, displayNumberMap, noop, false));
    expect(el.querySelector("pre")?.textContent).toBe("query \n");
    expect(el.querySelectorAll("sup.citation-ref")).toHaveLength(1);
  });

  it("the streaming cursor never lands in a code block", async () => {
    const md = `Some code:\n\n${FENCE}python\nprint(1)\n`;
    const el = await mount(renderMarkdownAnswer(md, "", sources, new Map(), noop, true));
    expect(el.querySelector("pre")?.textContent).not.toContain("streaming-cursor");
  });
});
