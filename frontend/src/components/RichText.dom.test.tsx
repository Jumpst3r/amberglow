// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { act, useRef, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { loadKatex } from "../lib/lazyKatex";
import RichText, { sourceTextMarkdown } from "./RichText";
import ReferenceList from "./conversation/ReferenceList";
import CitationHoverCard from "./conversation/CitationHoverCard";
import ExternalSourcePane from "./conversation/ExternalSourcePane";
import ResearchTrail from "./conversation/ResearchTrail";
import DocAiSummary from "./library/DocAiSummary";
import { renderCitedAnswer, renderMarkdownAnswer } from "./conversation/AnswerRenderer";
import { parseCitationsFromCitedAnswer } from "../utils/citationHelpers";
import type { AnswerStats, CitedAnswer, Source } from "../types/conversation";

// Every display path of model- or source-written text goes through RichText:
// a formula in it is set by KaTeX, and a price stays text.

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
  vi.useRealTimers();
});

beforeAll(async () => {
  await loadKatex();
});

const MATH = "a speedup of $20 \\sim 30\\%$ in $O(m+n \\log n)$ time, at $5 a run";

/** The element has both formulas set and the price as text. */
function expectMathSet(el: Element) {
  expect(el.querySelectorAll(".katex")).toHaveLength(2);
  expect(el.textContent).toContain("at $5 a run");
  expect(el.textContent).not.toContain("$O(");
  expect(el.querySelector("code.language-math")).toBeNull();
}

const noop = () => {};

describe("RichText, markdown mode (model prose)", () => {
  it("sets math, keeps prices and reads markdown", () => {
    const el = mount(<RichText text={`**Bold** and ${MATH}.`} />);
    expectMathSet(el);
    expect(el.querySelector("strong")?.textContent).toBe("Bold");
  });

  it("fixes LaTeX delimiters", () => {
    const el = mount(<RichText text={"with \\(\\tau = 0.2\\)"} />);
    expect(el.querySelectorAll(".katex")).toHaveLength(1);
  });

  it("renders no raw HTML or images", () => {
    const el = mount(<RichText text={'<b>x</b> <img src="/api/x"> ![a](/api/y)'} />);
    expect(el.querySelector("b")).toBeNull();
    expect(el.querySelector("img")).toBeNull();
  });

  it("inline: phrasing content only", () => {
    const el = mount(<span><RichText text={"# Title\n\n- one $x$\n- two"} inline /></span>);
    expect(el.querySelector("p, h1, ul, li")).toBeNull();
    expect(el.querySelectorAll(".katex")).toHaveLength(1);
    expect(el.textContent).toContain("Title");
  });
});

describe("RichText, math mode (source text)", () => {
  it("sets math, keeps prices", () => {
    expectMathSet(mount(<p><RichText text={MATH} mode="math" /></p>));
  });

  it("reads nothing else as markdown", () => {
    const text = "# Not a heading\n1. not a list *not em* _nor this_ <b>tag</b> [link](http://x) | a | $x$";
    const el = mount(<p><RichText text={text} mode="math" /></p>);
    expect(el.querySelector("h1, ol, li, em, b, a, p p")).toBeNull();
    expect(el.textContent).toContain("# Not a heading");
    expect(el.textContent).toContain("1. not a list *not em* _nor this_ <b>tag</b> [link](http://x) | a |");
    expect(el.querySelectorAll(".katex")).toHaveLength(1);
  });

  it("text without math is drawn as it is, without markdown", () => {
    const el = mount(<p><RichText text={"*a* $5 and $10"} mode="math" /></p>);
    expect(el.innerHTML).toBe("<p>*a* $5 and $10</p>");
  });

  it("applies the LaTeX text rules", () => {
    const el = mount(<p><RichText text={"we \\emph{propose} pages 3--5 for $n$"} mode="math" /></p>);
    expect(el.textContent).toMatch(/^we propose pages 3\u20135 for /);
    expect(el.querySelectorAll(".katex")).toHaveLength(1);
  });

  it("escapes every markdown mark outside formulas", () => {
    expect(sourceTextMarkdown("  a*b $x_1$ c_d").markdown).toBe("a\\*b $x_1$ c\\_d");
    expect(sourceTextMarkdown("p\n\n$y$").markdown).toBe("p\n$y$");
  });
});

const sources: Source[] = [
  { doc_id: "d1", file_name: "paper.pdf", page: 3, text: "", score: 1, description: "A Paper" },
];

describe("display paths", () => {
  it("answer body (cited) and its In short line", () => {
    const answer: CitedAnswer = {
      tldr: `In short, ${MATH}`,
      parts: [{ markdown: `${MATH} {cite:0}.`, references: [{ source_index: 1, quote: "$O(n)$ time" }] }],
    };
    const { displayNumberMap } = parseCitationsFromCitedAnswer(answer);
    const el = mount(renderCitedAnswer(answer, sources, displayNumberMap, noop));
    expectMathSet(el.querySelector(".tldr-text")!);
    const body = document.createElement("div");
    for (const p of el.querySelectorAll(".structured-answer > p")) body.appendChild(p.cloneNode(true));
    expectMathSet(body);
    expect(el.querySelectorAll("sup.citation-ref")).toHaveLength(1);
  });

  it("answer body (markdown)", () => {
    const el = mount(renderMarkdownAnswer(`${MATH} [^1|quoted].`, `Short: ${MATH}`, sources, new Map([["1\u0000quoted", 1]]), noop));
    expectMathSet(el.querySelector(".tldr-text")!);
    expectMathSet(el.querySelector(".structured-answer > p")!);
  });

  it("reference list quotes", () => {
    const el = mount(
      <ReferenceList
        citedItems={[{ sourceIndex: 1, verbatimQuote: MATH, displayNum: 1 }]}
        sources={sources}
        activePdf={null}
        onOpenPdf={noop}
      />,
    );
    expectMathSet(el.querySelector(".reference-quote")!);
  });

  it("citation hover card", () => {
    vi.useFakeTimers();
    function Harness() {
      const ref = useRef<HTMLDivElement | null>(null);
      return (
        <div ref={ref}>
          <sup className="citation-ref" data-num="1" data-tip-title="A Paper" data-tip-page="3" data-tip-quote={MATH}>1</sup>
          <CitationHoverCard rootRef={ref} />
        </div>
      );
    }
    const el = mount(<Harness />);
    const sup = el.querySelector("sup")!;
    act(() => {
      sup.dispatchEvent(new MouseEvent("mouseover", { bubbles: true }));
      vi.advanceTimersByTime(400);
    });
    expectMathSet(el.querySelector(".cite-card__quote")!);
  });

  it("outside paper: cited passage and abstract", () => {
    const el = mount(
      <ExternalSourcePane
        docId="ext:1"
        source={{ ...sources[0], doc_id: "ext:1", external: true, text: `Abstract: ${MATH}` }}
        quote={MATH}
        readOnly
        onClose={noop}
      />,
    );
    expectMathSet(el.querySelector(".external-source__quote blockquote")!);
    expectMathSet(el.querySelector(".external-source__abstract p")!);
  });

  it("research step labels", () => {
    const stats: AnswerStats = {
      research_trigger: "deepen",
      research_steps: [{ step: 1, action: "search_library", label: `Searching your library for “${MATH}”`, status: "done" }],
    };
    const el = mount(<ResearchTrail stats={stats} onOpen={noop} />);
    act(() => (el.querySelector(".research-trail__toggle") as HTMLButtonElement).click());
    expectMathSet(el.querySelector(".research-trail__label")!);
  });

  it("generated paper summary", () => {
    const el = mount(<DocAiSummary summary={`## Overview\n${MATH}\n\n## Results\nNone.`} />);
    expectMathSet(el.querySelector(".doc-ai-row__body")!);
  });
});
