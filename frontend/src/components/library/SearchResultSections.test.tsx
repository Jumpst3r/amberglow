// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";

// The author cards look people up; the abstracts never do.
vi.mock("../../lib/authFetch", () => ({ authFetch: () => new Promise(() => {}) }));

import SearchResultSections, { type AbstractMatch } from "./SearchResultSections";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
});

function abstract(n: number): AbstractMatch {
  return {
    docId: `d${n}`,
    title: `Paper ${n}`,
    byline: "Lee · 2020",
    snippet: `…strategies for [[hl]]partitioning[[/hl]] key-value stores ${n}…`,
  };
}

function mount(abstracts: AbstractMatch[], onOpenPaper = vi.fn()) {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  act(() => root!.render(
    <SearchResultSections
      authors={[]}
      annotations={[]}
      abstracts={abstracts}
      onOpenAuthor={() => {}}
      onFilterByAuthor={() => {}}
      onOpenAnnotation={() => {}}
      onOpenPaper={onOpenPaper}
    />,
  ));
  return host;
}

describe("SearchResultSections: abstracts", () => {
  it("shows nothing when nothing was found in an abstract", () => {
    expect(mount([]).textContent).toBe("");
  });

  it("shows each paper with its passage, the matched words marked", () => {
    const el = mount([abstract(1)]);
    expect(el.querySelector("#lib-xsearch-abstracts")?.textContent).toContain("In abstracts");
    expect(el.querySelector(".lib-xsearch__paper-title")?.textContent).toBe("Paper 1");
    expect(el.querySelector(".lib-xsearch__quote mark")?.textContent).toBe("partitioning");
    // The markers are markup, never text the reader sees.
    expect(el.textContent).not.toContain("[[hl]]");
  });

  it("opens the paper from its title and from its passage", () => {
    const onOpen = vi.fn();
    const el = mount([abstract(1)], onOpen);
    act(() => el.querySelector<HTMLButtonElement>(".lib-xsearch__paper-head")!.click());
    act(() => el.querySelector<HTMLButtonElement>(".lib-xsearch__hit-main")!.click());
    expect(onOpen).toHaveBeenCalledTimes(2);
    expect(onOpen).toHaveBeenCalledWith("d1");
  });

  it("shows six, then all on request", () => {
    const el = mount(Array.from({ length: 9 }, (_, i) => abstract(i)));
    expect(el.querySelectorAll(".lib-xsearch__paper")).toHaveLength(6);
    const more = el.querySelector<HTMLButtonElement>(".lib-xsearch__rule-more")!;
    expect(more.textContent).toBe("Show all 9");
    act(() => more.click());
    expect(el.querySelectorAll(".lib-xsearch__paper")).toHaveLength(9);
  });
});
