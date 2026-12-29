import { beforeEach, describe, expect, it, vi } from "vitest";

const store = new Map<string, unknown>();
vi.mock("./listCache", () => ({
  readList: vi.fn(async (key: string, owner: string) => (owner === "me@x" ? store.get(key) ?? null : null)),
  writeList: vi.fn((key: string, _owner: string, data: unknown) => { store.set(key, data); }),
}));
vi.mock("./documentsStore", () => ({ documentsOwner: () => "me@x" }));

import { isWithinCollection } from "./discoveryExclusions";
import { cachedPicks, forgetPicksOf, hydratePicks, rememberPicks, resetPicksCacheForTest } from "./picksCache";
import type { LibraryPick } from "./libraryPicks";

const items = [{ doi: "10.1/a", title: "A" }] as unknown as LibraryPick[];

describe("picksCache", () => {
  beforeEach(() => { store.clear(); resetPicksCacheForTest(); });

  it("remembers a shelf in this tab and for the next visit", async () => {
    rememberPicks("*", { enabled: true, items });
    expect(cachedPicks("*")?.items).toEqual(items);

    resetPicksCacheForTest(); // a new visit
    expect(cachedPicks("*")).toBeUndefined();
    await hydratePicks();
    expect(cachedPicks("*")).toEqual({ enabled: true, items });
  });

  it("keeps what this tab fetched over the copy from the last visit", async () => {
    store.set("library-picks", [["*", { enabled: true, items }]]);
    rememberPicks("*", { enabled: false, items: [] });
    await hydratePicks();
    expect(cachedPicks("*")).toEqual({ enabled: false, items: [] });
  });

  it("forgets a collection taken out of discovery, and what is nested in it", () => {
    const of = (collection: string) => ({ doi: collection, title: collection, collection }) as unknown as LibraryPick;
    const shelves = ["ML", "ML/Robustness", "ML/Robustness/Vision", "ML/Robustness 2"];
    rememberPicks("*", { enabled: true, items: shelves.map(of) });
    for (const s of shelves) rememberPicks(`=${s}`, { enabled: true, items: [of(s)] });

    forgetPicksOf((name) => isWithinCollection(name, "ML/Robustness"));

    expect(cachedPicks("*")?.items.map((p) => p.collection)).toEqual(["ML", "ML/Robustness 2"]);
    expect(shelves.map((s) => cachedPicks(`=${s}`)?.items.length)).toEqual([1, 0, 0, 1]);
  });
});
