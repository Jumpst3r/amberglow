// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { act, createRef } from "react";
import { createRoot, type Root } from "react-dom/client";
import LibraryHeader from "./LibraryHeader";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

beforeAll(() => {
  if (!window.matchMedia) {
    window.matchMedia = ((query: string) => ({
      matches: false, media: query, onchange: null,
      addListener: () => {}, removeListener: () => {},
      addEventListener: () => {}, removeEventListener: () => {}, dispatchEvent: () => false,
    })) as unknown as typeof window.matchMedia;
  }
});

let root: Root | null = null;
let host: HTMLDivElement | null = null;

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
});

function mount(overrides: Partial<Parameters<typeof LibraryHeader>[0]> = {}) {
  const props = {
    documents: [], collections: ["Thesis", "Teaching"], filteredCount: 0,
    search: "", setSearch: vi.fn(), filterYearFrom: 0, setFilterYearFrom: vi.fn(),
    filterCollection: "", setFilterCollection: vi.fn(),
    filterTags: [] as string[], setFilterTags: vi.fn(),
    sortField: "created" as const, sortDir: "desc" as const, setSortField: vi.fn(), setSortDir: vi.fn(),
    onResetPaging: vi.fn(), onUploadClick: vi.fn(),
    allTags: [{ id: "t1", name: "thermodynamics", color: "#f80" }],
    searchInputRef: createRef<HTMLInputElement>(),
    ...overrides,
  };
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  act(() => root!.render(<LibraryHeader {...props} />));
  return props;
}

const input = () => host!.querySelector<HTMLInputElement>(".lib-searchbar__input")!;
const options = () => [...host!.querySelectorAll<HTMLElement>('[role="option"]')];
const key = (target: EventTarget, k: string) =>
  act(() => { target.dispatchEvent(new KeyboardEvent("keydown", { key: k, bubbles: true, cancelable: true })); });

describe("LibraryHeader search suggestions", () => {
  it("offers matching collections and tags as filters", () => {
    mount({ search: "the" });
    act(() => input().focus());
    expect(options().map((o) => o.textContent)).toEqual([
      "collection:ThesisFilter",
      "tag:thermodynamicsFilter",
    ]);
  });

  it("filters to the collection picked with the keyboard and empties the field", () => {
    const props = mount({ search: "thes" });
    act(() => input().focus());
    key(input(), "ArrowDown");
    key(input(), "Enter");
    expect(props.setFilterCollection).toHaveBeenCalledWith("Thesis");
    expect(props.setSearch).toHaveBeenCalledWith("");
  });

  it("adds the tag picked with the mouse", () => {
    const setFilterTags = vi.fn();
    mount({ search: "thermo", setFilterTags });
    act(() => input().focus());
    act(() => options()[0].click());
    const update = setFilterTags.mock.calls[0][0] as (prev: string[]) => string[];
    expect(update([])).toEqual(["t1"]);
  });

  it("offers nothing that is already applied", () => {
    mount({ search: "thes", filterCollection: "Thesis" });
    act(() => input().focus());
    expect(options()).toHaveLength(0);
  });
});

describe("LibraryHeader double Escape", () => {
  it("clears the search and every filter", () => {
    const props = mount({ search: "x", filterCollection: "Thesis", filterTags: ["t1"], filterYearFrom: 2020 });
    key(document.body, "Escape");
    expect(props.setFilterCollection).not.toHaveBeenCalled();
    key(document.body, "Escape");
    expect(props.setFilterCollection).toHaveBeenCalledWith("");
    expect(props.setSearch).toHaveBeenCalledWith("");
    expect(props.setFilterTags).toHaveBeenCalledWith([]);
    expect(props.setFilterYearFrom).toHaveBeenCalledWith(0);
  });

  it("does nothing on two slow presses", () => {
    const clock = vi.spyOn(performance, "now");
    try {
      const props = mount({ filterCollection: "Thesis" });
      clock.mockReturnValue(1000);
      key(document.body, "Escape");
      clock.mockReturnValue(2000);
      key(document.body, "Escape");
      expect(props.setFilterCollection).not.toHaveBeenCalled();
    } finally {
      clock.mockRestore();
    }
  });
});
