import { beforeEach, describe, expect, it, vi } from "vitest";

/** A per-test localStorage: the suite runs without a DOM. */
function stubStorage(getItem?: (k: string) => string | null) {
  const store = new Map<string, string>();
  vi.stubGlobal("localStorage", {
    getItem: getItem ?? ((k: string) => store.get(k) ?? null),
    setItem: (k: string, v: string) => { store.set(k, v); },
    removeItem: (k: string) => { store.delete(k); },
    clear: () => store.clear(),
  });
}

describe("discoverSegment", () => {
  beforeEach(() => {
    vi.resetModules();
    vi.unstubAllGlobals();
    stubStorage();
  });

  it("maps paths to the half of Discover they belong to", async () => {
    const { discoverSegmentOf } = await import("./discoverSegment");
    expect(discoverSegmentOf("/library/citations")).toBe("collections");
    expect(discoverSegmentOf("/library/watches")).toBe("watching");
    expect(discoverSegmentOf("/library")).toBeNull();
    expect(discoverSegmentOf("/search")).toBeNull();
  });

  it("maps addresses to chips and back", async () => {
    const { chipOf, chipUrl } = await import("./discoverSegment");
    expect(chipOf("/library/citations", "")).toEqual({ kind: "all" });
    expect(chipOf("/library/citations", "?collection=Robot%20learning&open=10.1%2Fx"))
      .toEqual({ kind: "collection", name: "Robot learning" });
    // The unfiled bucket is the empty name, not "All".
    expect(chipOf("/library/citations", "?collection=")).toEqual({ kind: "collection", name: "" });
    expect(chipOf("/library/watches", "?topic=3")).toEqual({ kind: "watching" });
    expect(chipOf("/library", "")).toBeNull();
    expect(chipUrl({ kind: "collection", name: "A/B" })).toBe("/library/citations?collection=A%2FB");
    expect(chipUrl({ kind: "watching" })).toBe("/library/watches");
    expect(chipUrl({ kind: "all" })).toBe("/library/citations");
  });

  it("leads the tab to the last chip, starting on All", async () => {
    const { discoverTabTarget, rememberDiscoverChip } = await import("./discoverSegment");
    expect(discoverTabTarget()).toBe("/library/citations");
    rememberDiscoverChip({ kind: "watching" });
    expect(discoverTabTarget()).toBe("/library/watches");
    rememberDiscoverChip({ kind: "collection", name: "Vision" });
    expect(discoverTabTarget()).toBe("/library/citations?collection=Vision");
  });

  it("remembers the last chip across reloads", async () => {
    (await import("./discoverSegment")).rememberDiscoverChip({ kind: "collection", name: "Vision" });
    vi.resetModules();
    const { lastDiscoverUrl } = await import("./discoverSegment");
    expect(lastDiscoverUrl()).toBe("/library/citations?collection=Vision");
  });

  it("ignores a stored address that is not a chip's", async () => {
    stubStorage((k) => (k === "discover.last" ? "/settings" : null));
    const { lastDiscoverUrl } = await import("./discoverSegment");
    expect(lastDiscoverUrl()).toBe("/library/citations");
  });

  it("falls back to All when storage throws", async () => {
    stubStorage(() => { throw new Error("blocked"); });
    const { lastDiscoverUrl, rememberDiscoverChip } = await import("./discoverSegment");
    expect(lastDiscoverUrl()).toBe("/library/citations");
    // Writing still works in memory for the rest of the visit.
    rememberDiscoverChip({ kind: "watching" });
    expect(lastDiscoverUrl()).toBe("/library/watches");
  });
});
