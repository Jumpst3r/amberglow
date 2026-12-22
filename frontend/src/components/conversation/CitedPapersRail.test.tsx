// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import type { Source } from "../../types/conversation";
import { citedPapers } from "../../lib/citedPapers";
import CitedPapersRail from "./CitedPapersRail";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
function render(node: ReactNode) {
  const host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() => root!.render(node));
  return host;
}
afterEach(() => { act(() => root?.unmount()); root = null; document.body.innerHTML = ""; });

const source = (id: string, title: string) => ({ doc_id: id, description: title, file_name: `${id}.pdf`, page: 1 }) as unknown as Source;
const cite = (sourceIndex: number, quote: string) => ({ sourceIndex, verbatimQuote: quote, displayNum: 1, page: 3 });

describe("CitedPapersRail", () => {
  const turns = [
    { items: [cite(2, "b1"), cite(1, "a1"), cite(2, "b2")], sources: [source("a", "Paper A"), source("b", "Paper B")] },
    { items: [cite(1, "b3"), cite(2, "c1")], sources: [source("b", "Paper B"), source("c", "Paper C")] },
  ];

  it("lists each paper once, across every answer, at its first cited passage", () => {
    expect(citedPapers(turns).map((p) => [p.source.doc_id, p.item.verbatimQuote])).toEqual([["b", "b1"], ["a", "a1"], ["c", "c1"]]);
  });

  it("opens a paper at that passage", () => {
    const onOpen = vi.fn();
    const host = render(<CitedPapersRail turns={turns} onOpen={onOpen} />);
    expect(host.querySelector("h2")!.textContent).toBe("3 cited papers");
    act(() => host.querySelector("button")!.click());
    expect(onOpen).toHaveBeenCalledWith("b", expect.any(Number), "b1");
  });
});
