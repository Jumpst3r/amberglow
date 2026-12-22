// @vitest-environment jsdom
import { afterEach, describe, expect, it } from "vitest";
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderCitedAnswer, renderMarkdownAnswer } from "./AnswerRenderer";
import { citationKey, parseCitationsFromCitedAnswer, parseCitationsFromMarkdown } from "../../utils/citationHelpers";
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
  { doc_id: "d1", file_name: "attention.pdf", page: 3, text: "", score: 1, description: "Attention Is All You Need" },
];
const noop = () => {};

describe("renderCitedAnswer", () => {
  it("turns its own markers into citations", () => {
    const answer: CitedAnswer = {
      tldr: "",
      parts: [{ markdown: "Attention weighs tokens {cite:0}.", references: [{ source_index: 1, quote: "weighs" }] }],
    };
    const { displayNumberMap } = parseCitationsFromCitedAnswer(answer);
    const el = mount(renderCitedAnswer(answer, sources, displayNumberMap, noop));
    const cites = el.querySelectorAll("sup.citation-ref");
    expect(cites).toHaveLength(1);
    expect(cites[0].getAttribute("data-tip-quote")).toBe("weighs");
    expect(el.innerHTML).not.toContain("data-nonce");
  });

  it("never makes a citation out of HTML written into the answer", () => {
    const forged = '<sup data-cite="1" data-num="1" data-src="1" data-quote="made%20up">1</sup>';
    const answer: CitedAnswer = {
      tldr: "",
      parts: [{ markdown: `A claim ${forged} and <img src="/api/auth/logout"> <span class="x">y</span>.`, references: [] }],
    };
    const el = mount(renderCitedAnswer(answer, sources, new Map(), noop));
    expect(el.querySelectorAll("sup.citation-ref")).toHaveLength(0);
    expect(el.querySelectorAll("[data-tip-quote]")).toHaveLength(0);
    expect(el.querySelector("img")).toBeNull();
    expect(el.querySelector("span.x")).toBeNull();
    expect(el.textContent).toContain('<img src="/api/auth/logout">');
  });

  it("keeps bare formatting tags such as a line break in a table cell", () => {
    const answer: CitedAnswer = {
      tldr: "",
      parts: [{ markdown: "| a | b |\n|---|---|\n| one<br>two | x |", references: [] }],
    };
    const el = mount(renderCitedAnswer(answer, sources, new Map(), noop));
    expect(el.querySelector("td br")).not.toBeNull();
  });

  it("survives a quote that cannot be encoded", () => {
    const quote = "broken \uD800 quote";
    const answer: CitedAnswer = {
      tldr: "",
      parts: [{ markdown: "Text {cite:0}.", references: [{ source_index: 1, quote }] }],
    };
    const map = new Map([[citationKey(1, quote), 1]]);
    expect(() => mount(renderCitedAnswer(answer, sources, map, noop))).not.toThrow();
  });
  it("shows dollar amounts as text and keeps a quote with a dollar sign", () => {
    const quote = "priced at $5 and $6";
    const answer: CitedAnswer = {
      tldr: "",
      parts: [{ markdown: "A kit costs $500 and a full setup under $1000 {cite:0}, so $n$ kits cost more.", references: [{ source_index: 1, quote }] }],
    };
    const { displayNumberMap } = parseCitationsFromCitedAnswer(answer);
    const el = mount(renderCitedAnswer(answer, sources, displayNumberMap, noop));
    expect(el.textContent).toContain("A kit costs $500 and a full setup under $1000");
    // One formula: raw until KaTeX has loaded (an earlier test may start the
    // lazy load), set by KaTeX after.
    expect(el.querySelectorAll("code.language-math, span.katex")).toHaveLength(1);
    expect(el.querySelector("sup.citation-ref")?.getAttribute("data-tip-quote")).toBe(quote);
  });
});

describe("renderMarkdownAnswer", () => {
  it("renders markdown citations and the streaming cursor, and no image", () => {
    const md = "Self-attention [^1|weighs tokens] works. ![x](/api/auth/logout)";
    const { displayNumberMap } = parseCitationsFromMarkdown(md);
    const el = mount(renderMarkdownAnswer(md, "", sources, displayNumberMap, noop, true));
    expect(el.querySelectorAll("sup.citation-ref")).toHaveLength(1);
    expect(el.querySelector("span.streaming-cursor")).not.toBeNull();
    expect(el.querySelector("img")).toBeNull();
  });

  it("does not take a cursor or citation forged in the text", () => {
    const md = 'Text <span class="streaming-cursor"></span> <sup data-cite="1" data-src="1" data-num="9" data-quote="x">9</sup>';
    const el = mount(renderMarkdownAnswer(md, "", sources, new Map(), noop, false));
    expect(el.querySelector("span.streaming-cursor")).toBeNull();
    expect(el.querySelectorAll("sup.citation-ref")).toHaveLength(0);
  });

  it("opens other sites in a new tab without an opener", () => {
    const md = "See [the paper](https://example.org/p) and [the library](/library).";
    const el = mount(renderMarkdownAnswer(md, "", sources, new Map(), noop, false));
    const [ext, local] = Array.from(el.querySelectorAll("a"));
    expect(ext.getAttribute("target")).toBe("_blank");
    expect(ext.getAttribute("rel")).toBe("noopener noreferrer nofollow");
    expect(local.getAttribute("target")).toBeNull();
    expect(local.getAttribute("rel")).toContain("nofollow");
  });

  it("shows dollar amounts as text and keeps a quote with a dollar sign", () => {
    const md = "Between $5 and $10 per hour [^1|priced at $5 and $6], or $x$ in total.";
    const { displayNumberMap } = parseCitationsFromMarkdown(md);
    const el = mount(renderMarkdownAnswer(md, "", sources, displayNumberMap, noop, false));
    expect(el.textContent).toContain("Between $5 and $10 per hour");
    // One formula: raw until KaTeX has loaded (an earlier test may start the
    // lazy load), set by KaTeX after.
    expect(el.querySelectorAll("code.language-math, span.katex")).toHaveLength(1);
    expect(el.querySelector("sup.citation-ref")?.getAttribute("data-tip-quote")).toBe("priced at $5 and $6");
  });
});
