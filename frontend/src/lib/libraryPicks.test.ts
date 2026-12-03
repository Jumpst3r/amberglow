import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  discoverFeedUrl,
  isPickNavId,
  libraryPicksUrl,
  pickDoiFromNavId,
  pickNavId,
  pickScope,
  pickScopeKey,
  pickShelfLabel,
  picksHeldIn,
  unreportedToday,
  type LibraryPick,
} from "./libraryPicks";

describe("pickScope", () => {
  const base = { filterCollection: "", narrowed: false, bulkMode: false };

  it("asks for every collection on All papers and one inside a collection", () => {
    expect(pickScope(base)).toEqual({ kind: "all" });
    expect(pickScope({ ...base, filterCollection: "ML/Robustness" })).toEqual({ kind: "collection", collection: "ML/Robustness" });
  });

  it("stays out of searches, selections and shelves that are not the reader's own", () => {
    expect(pickScope({ ...base, narrowed: true })).toBeNull();
    expect(pickScope({ ...base, bulkMode: true })).toBeNull();
    for (const shelf of ["__readlater", "__trash", "__archive", "__uncategorized", "shared:abc"]) {
      expect(pickScope({ ...base, filterCollection: shelf })).toBeNull();
    }
  });

  it("keys and URLs follow the scope", () => {
    expect(pickScopeKey(null)).toBe("");
    expect(pickScopeKey({ kind: "all" })).toBe("*");
    expect(pickScopeKey({ kind: "collection", collection: "" })).toBe("=");
    expect(libraryPicksUrl({ kind: "all" })).toBe("/api/user/library-picks");
    expect(libraryPicksUrl({ kind: "collection", collection: "A & B" })).toBe("/api/user/library-picks?collection=A%20%26%20B");
  });
});

describe("pick nav ids", () => {
  it("round-trip a DOI without colliding with document ids", () => {
    const id = pickNavId("10.1145/ABC");
    expect(isPickNavId(id)).toBe(true);
    expect(pickDoiFromNavId(id)).toBe("10.1145/abc");
    expect(isPickNavId("3f2a9c1e-doc")).toBe(false);
    expect(isPickNavId(null)).toBe(false);
  });

  it("names shelves by their own name", () => {
    expect(pickShelfLabel("ML/Robustness")).toBe("Robustness");
    expect(pickShelfLabel("")).toBe("Unfiled");
    expect(discoverFeedUrl("ML/Robustness")).toBe("/library/citations?collection=ML%2FRobustness");
  });
});

describe("unreportedToday", () => {
  beforeEach(() => {
    const store = new Map<string, string>();
    vi.stubGlobal("window", {
      localStorage: {
        getItem: (k: string) => store.get(k) ?? null,
        setItem: (k: string, v: string) => { store.set(k, v); },
      },
    });
  });
  afterEach(() => { vi.unstubAllGlobals(); });

  it("reports each pick once a day", () => {
    const day1 = new Date("2026-11-20T10:00:00Z");
    expect(unreportedToday(["10.1/A", "10.1/b"], day1)).toEqual(["10.1/a", "10.1/b"]);
    expect(unreportedToday(["10.1/a", "10.1/c"], day1)).toEqual(["10.1/c"]);
    const day2 = new Date("2026-11-21T10:00:00Z");
    expect(unreportedToday(["10.1/a"], day2)).toEqual(["10.1/a"]);
  });

  it("reports everything when storage is unavailable", () => {
    vi.stubGlobal("window", { localStorage: { getItem: () => { throw new Error("blocked"); }, setItem: () => { throw new Error("blocked"); } } });
    expect(unreportedToday(["10.1/a"])).toEqual(["10.1/a"]);
    expect(unreportedToday(["10.1/a"])).toEqual(["10.1/a"]);
  });
});

describe("picksHeldIn", () => {
  const pick = (doi: string, title: string) => ({ doi, title, collection: "Agents" }) as LibraryPick;
  const picks = [
    pick("10.1145/zta", "Agent-ZTA: A chain-Aware Zero Trust Model for Multi-Agent Delegation"),
    pick("10.1145/acca", "Assurance-Conditioned Continuous Authorization for Autonomous AI Agents"),
    pick("10.1145/intro", "Introduction"),
  ];

  it("matches a paper imported by hand under another DOI, or none, by its title", () => {
    const held = picksHeldIn(picks, [
      { doi: "10.48550/arXiv.2601.1", description: "Agent-ZTA: a chain-aware zero trust model for multi-agent delegation." },
      { doi: "", description: "Introduction" },
    ]);
    expect(held.map((p) => p.doi)).toEqual(["10.1145/zta"]);
  });

  it("matches by DOI whatever the title says", () => {
    const held = picksHeldIn(picks, [{ doi: "10.1145/ACCA", description: "acca.pdf" }]);
    expect(held.map((p) => p.doi)).toEqual(["10.1145/acca"]);
  });

  it("holds nothing in an empty library", () => {
    expect(picksHeldIn(picks, [])).toEqual([]);
  });
});
