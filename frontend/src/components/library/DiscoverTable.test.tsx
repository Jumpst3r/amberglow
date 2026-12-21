// @vitest-environment jsdom
import { afterEach, describe, expect, it } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { DiscoverTableRow } from "./DiscoverTable";
import type { DiscoveryItem } from "../../lib/discovery";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
});

function item(over: Partial<DiscoveryItem> = {}): DiscoveryItem {
  return {
    doi: "10.1/x",
    title: "A Paper",
    authors: "A. Author",
    pub_year: "2026",
    venue: "A Venue",
    seeds: [],
    overlap: 2,
    seed_read_later: false,
    seed_opened: false,
    newest_seed_at: "2026-01-01T00:00:00Z",
    score: 50,
    signals: [],
    llm_relevance: -1,
    cited_by: 12,
    citations_per_year: -1,
    venue_type: "",
    peer_reviewed: false,
    preprint: false,
    reason: "Builds on two of your classics.",
    ...over,
  };
}

function render(it: DiscoveryItem, showPick: boolean) {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  act(() => root!.render(
    <DiscoverTableRow
      item={it}
      cols={["rank", "title", "year", "cited", "overlap", "actions"]}
      rank={1}
      imported={false}
      selected
      focused={false}
      tabbable
      taxonomyVenues={[]}
      onSelect={() => {}}
      onFocus={() => {}}
      onHide={() => {}}
      showPick={showPick}
    />,
  ));
  return host;
}

describe("DiscoverTableRow", () => {
  it("marks a pick when the list mixes picks and other papers", () => {
    const el = render(item(), true);
    expect(el.querySelector(".dsc-row__pick")?.textContent).toBe("Pick");
  });

  it("drops the mark when every row is a pick, keeping the reason on the title", () => {
    const el = render(item(), false);
    expect(el.querySelector(".dsc-row__pick")).toBeNull();
    expect(el.querySelector(".dsc-row__title")?.getAttribute("title")).toContain("Builds on two of your classics.");
  });

  it("names the hide button for what it does", () => {
    const el = render(item(), true);
    const hide = el.querySelector(".dsc-row__hide");
    expect(hide?.getAttribute("aria-label")).toBe("Not relevant: hide A Paper from this collection");
    expect(hide?.getAttribute("title")).toMatch(/^Not relevant/);
  });

  it("explains a year moved back from a future issue", () => {
    const el = render(item({ issue_year: "2027" }), true);
    expect(el.querySelector(".dsc-cell--year")?.getAttribute("title")).toContain("2027 issue");
  });
});
