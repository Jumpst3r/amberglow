// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import ReferenceList from "./ReferenceList";
import { renderCitedAnswer } from "./AnswerRenderer";
import { buildMarkdownExport, citationPage, parseCitationsFromCitedAnswer } from "../../utils/citationHelpers";
import type { CitedAnswer, ConversationData, Source } from "../../types/conversation";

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

// One paper retrieved as two passages on different pages, and a third
// passage whose quote the server found on the page after it.
const sources: Source[] = [
  { doc_id: "paper", file_name: "sched.pdf", description: "A Scheduling Paper", page: 2, text: "Tasks go to the least loaded worker.", score: 0.9 },
  { doc_id: "paper", file_name: "sched.pdf", description: "A Scheduling Paper", page: 6, text: "Late tasks move to another rack.", score: 0.8 },
  { doc_id: "paper", file_name: "sched.pdf", description: "A Scheduling Paper", page: 8, text: "Workers report their queues.", score: 0.7 },
];
const answer: CitedAnswer = {
  tldr: "",
  parts: [{
    markdown: "Placement {cite:0}, migration {cite:1}, and reporting {cite:2}.",
    references: [
      { source_index: 1, quote: "Tasks go to the least loaded worker.", page: 2 },
      { source_index: 2, quote: "Late tasks move to another rack." },
      { source_index: 3, quote: "the coordinator reads every queue", page: 9 },
    ],
  }],
};

describe("a reference's page", () => {
  it("prefers the server's quote page, else the source's", () => {
    expect(citationPage(sources[2], 9)).toBe(9);
    expect(citationPage(sources[2], undefined)).toBe(8);
    expect(citationPage(sources[2], 0)).toBe(8);
  });

  it("is each row's own in the list when one paper is cited on several pages", () => {
    const { citedItems } = parseCitationsFromCitedAnswer(answer);
    const onOpenPdf = vi.fn();
    const el = mount(<ReferenceList citedItems={citedItems} sources={sources} activePdf={null} onOpenPdf={onOpenPdf} />);
    expect(el.querySelectorAll(".reference-group")).toHaveLength(1);
    const metas = [...el.querySelectorAll(".reference-meta")].map((m) => m.textContent);
    expect(metas).toEqual(["p. 2", "p. 6", "p. 9"]);
    act(() => el.querySelectorAll<HTMLElement>(".reference-item")[1].click());
    expect(onOpenPdf).toHaveBeenLastCalledWith("paper", 6, "Late tasks move to another rack.");
    act(() => el.querySelectorAll<HTMLElement>(".reference-item")[2].click());
    expect(onOpenPdf).toHaveBeenLastCalledWith("paper", 9, "the coordinator reads every queue");
  });

  it("is the same in the citation's preview, its click and the list", () => {
    const { displayNumberMap, citedItems } = parseCitationsFromCitedAnswer(answer);
    const onCite = vi.fn();
    const el = mount(
      <>
        {renderCitedAnswer(answer, sources, displayNumberMap, onCite)}
        <ReferenceList citedItems={citedItems} sources={sources} activePdf={null} onOpenPdf={vi.fn()} />
      </>,
    );
    const tips = [...el.querySelectorAll<HTMLElement>("sup.citation-ref")].map((s) => s.dataset.tipPage);
    const metas = [...el.querySelectorAll(".reference-meta")].map((m) => m.textContent?.replace("p. ", ""));
    expect(tips).toEqual(["2", "6", "9"]);
    expect(metas).toEqual(tips);
    act(() => el.querySelectorAll<HTMLElement>("sup.citation-ref")[2].click());
    expect(onCite).toHaveBeenLastCalledWith(2, "the coordinator reads every queue", 9);
  });

  it("marks only the row whose page is open as active", () => {
    const { citedItems } = parseCitationsFromCitedAnswer(answer);
    const el = mount(
      <ReferenceList
        citedItems={citedItems}
        sources={sources}
        activePdf={{ docId: "paper", page: 9, highlightText: "the coordinator reads every queue" }}
        onOpenPdf={vi.fn()}
      />,
    );
    const active = [...el.querySelectorAll(".reference-item")].map((r) => r.classList.contains("reference-item--active"));
    expect(active).toEqual([false, false, true]);
  });

  it("is the quote's page in the Markdown export", () => {
    const { citedItems } = parseCitationsFromCitedAnswer(answer);
    const data = { query: "q", sources } as ConversationData;
    const md = buildMarkdownExport(data, "cited", null, citedItems, [], answer);
    expect(md).toContain("[^2]: A Scheduling Paper, p. 6");
    expect(md).toContain("[^3]: A Scheduling Paper, p. 9");
  });
});
