// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act, createRef } from "react";
import { createRoot, type Root } from "react-dom/client";
import SourcesRail, { type RailTurn } from "./SourcesRail";
import type { CitationItem, Source } from "../../types/conversation";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
});

const src = (doc_id: string, description: string, page: number): Source =>
  ({ doc_id, file_name: `${doc_id}.pdf`, description, page, text: "passage", score: 1 });
const item = (sourceIndex: number, displayNum: number, verbatimQuote: string): CitationItem =>
  ({ sourceIndex, displayNum, verbatimQuote });

// Two passages of paper A (pages 2 and 5) and one of paper B.
const sources = [src("a", "Paper A", 2), src("b", "Paper B", 7), src("a", "Paper A", 5)];
const turns: RailTurn[] = [{ question: null, sources, citedItems: [item(1, 1, "q1"), item(2, 2, "q2"), item(3, 3, "q3")] }];

function mount(t: RailTurn[], onOpen = vi.fn(), activeDoc?: string) {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  const column = createRef<HTMLElement>();
  const active = activeDoc ? { docId: activeDoc, page: 1, highlightText: "" } : null;
  act(() => root!.render(<><article ref={column} /><SourcesRail turns={t} activePdf={active} onOpen={onOpen} rootRef={column} /></>));
  return host;
}

describe("SourcesRail", () => {
  it("lists each cited paper once, in the order the answer first cites it, with its numbers and pages", () => {
    const el = mount(turns);
    const cards = el.querySelectorAll(".source-card");
    expect([...cards].map((c) => c.querySelector(".source-card__title")?.textContent)).toEqual(["Paper A", "Paper B"]);
    expect([...cards[0].querySelectorAll(".source-card__num")].map((b) => b.textContent)).toEqual(["1", "3"]);
    expect(cards[0].querySelector(".source-card__pages")?.textContent).toBe("p. 2, 5");
    expect(el.querySelector(".sources-rail__head span")?.textContent).toBe("2 papers");
  });

  it("opens a paper at its first cited passage, and a number at its own", () => {
    const onOpen = vi.fn();
    const el = mount(turns, onOpen);
    act(() => el.querySelector<HTMLButtonElement>(".source-card__open")!.click());
    expect(onOpen).toHaveBeenLastCalledWith("a", 2, "q1");
    act(() => el.querySelectorAll<HTMLButtonElement>(".source-card__num")[1].click());
    expect(onOpen).toHaveBeenLastCalledWith("a", 5, "q3");
  });

  it("marks the paper open in the rail", () => {
    const el = mount(turns, vi.fn(), "b");
    expect([...el.querySelectorAll(".source-card")].map((c) => c.classList.contains("is-open"))).toEqual([false, true]);
  });

  it("heads each answer's papers with its question once there are follow-ups", () => {
    const el = mount([...turns, { question: "And B?", sources, citedItems: [item(2, 1, "q2")] }]);
    expect([...el.querySelectorAll(".sources-rail__question")].map((q) => q.textContent)).toEqual(["First answer", "And B?"]);
  });

  it("draws nothing for an answer that cites nothing", () => {
    const el = mount([{ question: null, sources, citedItems: [] }]);
    expect(el.querySelector(".sources-rail")).toBeNull();
  });
});
