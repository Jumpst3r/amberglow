import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  clearLibraryReturn, peekLibraryReturn, registerLibraryViewSource, rememberLibraryView,
  subscribeLibraryReturn, type LibraryReturnView,
} from "./libraryReturn";

const view: LibraryReturnView = {
  path: "/library/doc/abc",
  scope: "Thesis/Methods",
  search: "graph",
  filterYearFrom: 2019,
  filterVenues: ["NeurIPS"],
  filterTags: [],
  filterTaxonomyVenueIDs: [],
  filterMissingMetadata: false,
  sortField: "year",
  sortDir: "desc",
  preSearchSort: null,
  visibleCount: 120,
  scrollTop: 840,
  detailTab: null,
};

describe("libraryReturn", () => {
  beforeEach(() => clearLibraryReturn());

  it("remembers nothing when no library page is mounted", () => {
    rememberLibraryView();
    expect(peekLibraryReturn()).toBeNull();
  });

  it("writes down the mounted page's view, with what the caller adds", () => {
    const off = registerLibraryViewSource(() => view);
    rememberLibraryView({ detailTab: "notes" });
    off();
    expect(peekLibraryReturn()).toEqual({ ...view, detailTab: "notes" });
  });

  it("tells subscribers when a view is saved and when it is dropped", () => {
    const off = registerLibraryViewSource(() => view);
    const heard = vi.fn();
    const unsubscribe = subscribeLibraryReturn(heard);
    rememberLibraryView();
    clearLibraryReturn();
    clearLibraryReturn(); // nothing left to drop: no third call
    unsubscribe();
    off();
    expect(heard).toHaveBeenCalledTimes(2);
    expect(peekLibraryReturn()).toBeNull();
  });
});
