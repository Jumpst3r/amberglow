import { describe, it, expect } from "vitest";
import {
  SCOPE_ALL, SCOPE_ARCHIVE, SCOPE_READ_LATER, SCOPE_TRASH, SCOPE_UNCATEGORIZED,
  filingsOf, isLibraryListPath, isUnfiled, libraryScopeUrl, scopeFromSearch, searchWithScope,
} from "./libraryScope";

describe("filingsOf / isUnfiled", () => {
  it("reads the membership set, not the legacy primary field", () => {
    // What the API returned for a paper filed in "test" (UI audit #8).
    const doc = { collection: "", collections: ["test"] };
    expect(filingsOf(doc)).toEqual(["test"]);
    expect(isUnfiled(doc)).toBe(false);
  });
  it("falls back to the legacy field when there is no set", () => {
    expect(filingsOf({ collection: "Thesis", collections: [] })).toEqual(["Thesis"]);
    expect(filingsOf({ collection: "Thesis" })).toEqual(["Thesis"]);
  });
  it("is unfiled only with neither", () => {
    expect(isUnfiled({ collection: "", collections: [] })).toBe(true);
    expect(isUnfiled({ collection: "" })).toBe(true);
  });
});

describe("the shelf in the address", () => {
  it("knows the list routes", () => {
    expect(isLibraryListPath("/library")).toBe(true);
    expect(isLibraryListPath("/library/")).toBe(true);
    expect(isLibraryListPath("/library/doc/abc")).toBe(true);
    expect(isLibraryListPath("/library/citations")).toBe(false);
    expect(isLibraryListPath("/library/watches")).toBe(false);
    expect(isLibraryListPath("/chat")).toBe(false);
  });

  it("round-trips every kind of scope", () => {
    for (const scope of [SCOPE_UNCATEGORIZED, SCOPE_READ_LATER, SCOPE_ARCHIVE, SCOPE_TRASH, "Thesis", "Thesis/Related Work", "shared:42"]) {
      expect(scopeFromSearch(searchWithScope("", scope))).toBe(scope);
    }
  });

  it("spells the shelves readably", () => {
    expect(libraryScopeUrl(SCOPE_UNCATEGORIZED)).toBe("/library?shelf=unfiled");
    expect(libraryScopeUrl(SCOPE_READ_LATER)).toBe("/library?shelf=read-later");
    expect(libraryScopeUrl("Thesis")).toBe("/library?collection=Thesis");
    expect(libraryScopeUrl(SCOPE_ALL)).toBe("/library");
  });

  it("names no scope when the address has none or a bad one", () => {
    expect(scopeFromSearch("")).toBeNull();
    expect(scopeFromSearch("?shelf=nonsense")).toBeNull();
    expect(scopeFromSearch("?collection=")).toBeNull();
    expect(scopeFromSearch("?collection=__trash")).toBeNull();
  });

  it("reads the shared-collection links notifications already make", () => {
    expect(scopeFromSearch("?collection=shared:7")).toBe("shared:7");
  });

  it("keeps the other parameters", () => {
    expect(searchWithScope("?shared_url=x&shelf=trash", "Thesis")).toBe("?shared_url=x&collection=Thesis");
    expect(searchWithScope("?collection=Thesis&q=1", SCOPE_ALL)).toBe("?q=1");
  });
});
