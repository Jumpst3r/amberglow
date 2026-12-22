import { describe, expect, it } from "vitest";
import {
  collectionCount,
  collectionRowTitle,
  collectionsWithoutDiscovery,
  feedCountLabel,
  feedPoolTitle,
  collectionHeadline,
  collectionHasChildren,
  collectionHint,
  discoveryMapUrl,
  collectionLabel,
  collectionOwnLabel,
  collectionDepth,
  collectionParentPath,
  collectionState,
  compactCount,
  feedHasSimilarity,
  similarityMeter,
  filterDiscoveries,
  hasActiveFilters,
  isExplorable,
  laneSeedHeading,
  laneTieText,
  noDiscoveryFilters,
  restorePaper,
  sortCollections,
  sortDiscoveries,
  withoutPaper,
  type DiscoveryCollection,
  type DiscoveryItem,
  type DiscoveryResponse,
  type DiscoverySeed,
} from "./discovery";

function seed(title: string, n = 1): DiscoverySeed {
  return { doc_id: `doc-${title}-${n}`, title };
}

function item(over: Partial<DiscoveryItem> = {}): DiscoveryItem {
  return {
    doi: "10.1/x",
    title: "A Paper",
    authors: "A. Author",
    pub_year: "2024",
    venue: "A Venue",
    seeds: [seed("Seed Paper")],
    overlap: 1,
    seed_read_later: false,
    seed_opened: false,
    newest_seed_at: "2026-01-01T00:00:00Z",
    score: 50,
    signals: ["Cites 1 paper in this collection"],
    llm_relevance: -1,
    cited_by: -1,
    citations_per_year: -1,
    venue_type: "",
    peer_reviewed: false,
    preprint: false,
    ...over,
  };
}

function collection(over: Partial<DiscoveryCollection> = {}): DiscoveryCollection {
  return {
    name: "Robotics",
    documents: 4,
    with_citations: 4,
    candidates: 12,
    updated_at: "2026-01-01T00:00:00Z",
    ...over,
  };
}

describe("filterDiscoveries", () => {
  const items = [
    item({ doi: "10.1/a", title: "Learned Index Structures" }),
    item({ doi: "10.1/b", title: "Something Else", authors: "B. Writer", venue: "VLDB" }),
    item({
      doi: "10.1/c",
      title: "Third",
      seeds: [seed("A Cited Work")],
      reason: "Extends your indexing work.",
      llm_relevance: 90,
    }),
  ];

  it("searches titles", () => {
    const got = filterDiscoveries(items, { ...noDiscoveryFilters, query: "learned" });
    expect(got.map((i) => i.doi)).toEqual(["10.1/a"]);
  });

  it("searches the papers a discovery builds on", () => {
    const got = filterDiscoveries(items, { ...noDiscoveryFilters, query: "cited work" });
    expect(got.map((i) => i.doi)).toEqual(["10.1/c"]);
  });

  it("searches the model's own reason", () => {
    const got = filterDiscoveries(items, { ...noDiscoveryFilters, query: "indexing" });
    expect(got.map((i) => i.doi)).toEqual(["10.1/c"]);
  });

  it("narrows to papers the model actually recommended", () => {
    const got = filterDiscoveries(items, { ...noDiscoveryFilters, recommendedOnly: true });
    expect(got.map((i) => i.doi)).toEqual(["10.1/c"]);
  });

  it("combines filters", () => {
    expect(
      filterDiscoveries(items, { ...noDiscoveryFilters, query: "third", recommendedOnly: true }).map((i) => i.doi)
    ).toEqual(["10.1/c"]);
    expect(filterDiscoveries(items, { ...noDiscoveryFilters, query: "learned", recommendedOnly: true })).toEqual([]);
  });
});

describe("sortDiscoveries", () => {
  const items = [
    item({ doi: "10.1/a", title: "Beta", overlap: 1, pub_year: "2020", score: 10 }),
    item({ doi: "10.1/b", title: "Alpha", overlap: 5, pub_year: "2015", score: 8 }),
    item({ doi: "10.1/c", title: "Gamma", overlap: 2, pub_year: "2026", score: 9 }),
  ];

  it("leaves the server ranking alone for best-match", () => {
    expect(sortDiscoveries(items, "relevance").map((i) => i.doi)).toEqual(["10.1/a", "10.1/b", "10.1/c"]);
  });

  it("sorts by overlap", () => {
    expect(sortDiscoveries(items, "overlap").map((i) => i.doi)).toEqual(["10.1/b", "10.1/c", "10.1/a"]);
  });

  it("sorts by citation count, unknown counts last", () => {
    const cited = [
      item({ doi: "10.1/unknown", cited_by: -1, score: 99 }),
      item({ doi: "10.1/zero", cited_by: 0 }),
      item({ doi: "10.1/many", cited_by: 900 }),
      item({ doi: "10.1/some", cited_by: 12 }),
    ];
    expect(sortDiscoveries(cited, "cited").map((i) => i.doi)).toEqual(["10.1/many", "10.1/some", "10.1/zero", "10.1/unknown"]);
  });

  it("sorts by year", () => {
    expect(sortDiscoveries(items, "year").map((i) => i.doi)).toEqual(["10.1/c", "10.1/a", "10.1/b"]);
  });

  it("sorts by title", () => {
    expect(sortDiscoveries(items, "title").map((i) => i.title)).toEqual(["Alpha", "Beta", "Gamma"]);
  });

  it("never mutates the input", () => {
    const before = items.map((i) => i.doi);
    sortDiscoveries(items, "title");
    expect(items.map((i) => i.doi)).toEqual(before);
  });
});

describe("collectionState", () => {
  it("reports a collection with something to open", () => {
    expect(collectionState(collection({ candidates: 7 }))).toBe("ready");
    expect(isExplorable(collection({ candidates: 7 }))).toBe(true);
  });

  it("distinguishes a collection still waiting on citation data", () => {
    const c = collection({ with_citations: 0, candidates: 0 });
    expect(collectionState(c)).toBe("waiting");
    expect(collectionHeadline(c)).toBe("Looking up citations");
    expect(isExplorable(c)).toBe(false);
  });

  it("distinguishes a collection whose citers the user already owns", () => {
    const c = collection({ with_citations: 4, candidates: 0 });
    expect(collectionState(c)).toBe("none");
    expect(collectionHint(c)).toContain("already in your library");
  });

  it("reports an empty collection", () => {
    expect(collectionState(collection({ documents: 0, with_citations: 0, candidates: 0 }))).toBe("empty");
  });

  it("keeps ready rows focused on the actionable candidate count", () => {
    expect(collectionHint(collection({ documents: 10, with_citations: 3, candidates: 5 })))
      .toBe("");
  });

  it("counts papers in the headline, in the singular where it should", () => {
    expect(collectionHeadline(collection({ candidates: 1 }))).toBe("1 paper cites this");
    expect(collectionHeadline(collection({ candidates: 9 }))).toBe("9 papers cite this");
  });

  it("explains when a parent count includes nested collections", () => {
    const parent = collection({ name: "Thesis", documents: 9, candidates: 2 });
    expect(collectionHint(parent, true)).toBe("");
    expect(collectionOwnLabel("Thesis/Related Work")).toBe("Related Work");
    expect(collectionDepth("Thesis/Related Work/Seminal")).toBe(2);
    expect(collectionParentPath("Thesis/Related Work")).toBe("Thesis");
    expect(collectionHasChildren([
      parent,
      collection({ name: "Thesis/Related Work" }),
    ], "Thesis")).toBe(true);
  });
});

describe("sortCollections", () => {
  it("keeps top-level collections in alphabetical tree order", () => {
    const got = sortCollections([
      collection({ name: "Quiet", candidates: 0, with_citations: 4 }),
      collection({ name: "Waiting", candidates: 0, with_citations: 0 }),
      collection({ name: "Busy", candidates: 30 }),
      collection({ name: "Small", candidates: 2 }),
    ]);
    expect(got.map((c) => c.name)).toEqual(["Busy", "Quiet", "Small", "Waiting"]);
  });

  it("orders sibling paths by their own collection names", () => {
    const got = sortCollections([
      collection({ name: "Older", candidates: 5, updated_at: "2025-01-01T00:00:00Z" }),
      collection({ name: "Newer", candidates: 5, updated_at: "2026-05-01T00:00:00Z" }),
    ]);
    expect(got.map((c) => c.name)).toEqual(["Newer", "Older"]);
  });

  it("never mutates the input", () => {
    const input = [collection({ name: "A", candidates: 1 }), collection({ name: "B", candidates: 9 })];
    sortCollections(input);
    expect(input.map((c) => c.name)).toEqual(["A", "B"]);
  });

  it("keeps parents directly before their descendants", () => {
    const got = sortCollections([
      collection({ name: "Teaching" }),
      collection({ name: "Thesis/Related Work" }),
      collection({ name: "Thesis" }),
      collection({ name: "Thesis/Drafts" }),
    ]);
    expect(got.map((c) => c.name)).toEqual([
      "Teaching",
      "Thesis",
      "Thesis/Drafts",
      "Thesis/Related Work",
    ]);
  });
});

describe("collectionLabel", () => {
  it("names the unfiled bucket rather than showing a blank", () => {
    expect(collectionLabel("")).toBe("Unfiled papers");
    expect(collectionLabel("Robotics")).toBe("Robotics");
  });
});

describe("hasActiveFilters", () => {
  it("is false for the resting state", () => {
    expect(hasActiveFilters(noDiscoveryFilters)).toBe(false);
  });

  it("is true once anything is set", () => {
    expect(hasActiveFilters({ ...noDiscoveryFilters, query: "x" })).toBe(true);
    expect(hasActiveFilters({ ...noDiscoveryFilters, recommendedOnly: true })).toBe(true);
  });
});

describe("answering a recommendation", () => {
  function feed(...dois: string[]): DiscoveryResponse {
    return {
      collection: collection(),
      items: dois.map((doi) => item({ doi, title: `Paper ${doi}` })),
      total_candidates: dois.length,
      handled: 0,
      ranked: false,
    };
  }

  it("takes the paper out and counts it as handled", () => {
    const got = withoutPaper(feed("10.1/a", "10.1/b", "10.1/c"), "10.1/b");
    expect(got.items.map((i) => i.doi)).toEqual(["10.1/a", "10.1/c"]);
    expect(got.handled).toBe(1);
  });

  it("matches the DOI however it was cased", () => {
    expect(withoutPaper(feed("10.1/MixedCase"), "10.1/mixedcase").items).toEqual([]);
  });

  it("leaves a feed that never held the paper exactly as it was", () => {
    const before = feed("10.1/a");
    const after = withoutPaper(before, "10.1/zzz");
    expect(after).toBe(before);
  });

  it("never mutates the feed it was given", () => {
    const before = feed("10.1/a", "10.1/b");
    withoutPaper(before, "10.1/a");
    expect(before.items.map((i) => i.doi)).toEqual(["10.1/a", "10.1/b"]);
    expect(before.handled).toBe(0);
  });

  it("puts an undone paper back where it was, not at the top", () => {
    const before = feed("10.1/a", "10.1/b", "10.1/c");
    const hidden = withoutPaper(before, "10.1/b");
    const undone = restorePaper(hidden, before.items[1], 1);
    expect(undone.items.map((i) => i.doi)).toEqual(["10.1/a", "10.1/b", "10.1/c"]);
    expect(undone.handled).toBe(0);
  });

  it("clamps a position the list has since outgrown", () => {
    const shrunk = feed("10.1/a");
    const undone = restorePaper(shrunk, item({ doi: "10.1/late" }), 9);
    expect(undone.items.map((i) => i.doi)).toEqual(["10.1/a", "10.1/late"]);
  });

  it("cannot duplicate a row when undo is pressed twice", () => {
    const once = restorePaper(feed("10.1/a"), item({ doi: "10.1/a" }), 0);
    expect(once.items).toHaveLength(1);
    expect(once.handled).toBe(0);
  });
});

describe("compactCount", () => {
  it("abbreviates large counts without rounding up", () => {
    expect([0, 999, 1000, 1299, 9999, 12345, 999999, 1250000].map(compactCount))
      .toEqual(["0", "999", "1k", "1.2k", "9.9k", "12k", "999k", "1.2M"]);
  });
});

describe("discoveryMapUrl", () => {
  it("points the discovery map at the paper by its document id", () => {
    expect(discoveryMapUrl("a1b2")).toBe("/library/citations?paper=a1b2");
  });
  it("encodes the id so it survives as a query value", () => {
    expect(discoveryMapUrl("a b&c")).toBe("/library/citations?paper=a%20b%26c");
  });
});

describe("discovery lanes", () => {
  const base = {
    title: "T", authors: "", pub_year: "2025", venue: "", seeds: [], overlap: 2,
    seed_read_later: false, seed_opened: false, newest_seed_at: "", score: 1, signals: [],
    llm_relevance: -1, cited_by: -1, citations_per_year: -1, venue_type: "", peer_reviewed: false, preprint: false,
  };
  const cites = { ...base, doi: "a" };
  const foundation = { ...base, doi: "b", lane: "foundation" as const, lanes: ["foundation" as const] };
  const both = { ...base, doi: "c", lane: "cites" as const, lanes: ["cites" as const, "coupling" as const], strength: 2 };

  it("filters on every lane that found a paper", () => {
    const got = filterDiscoveries([cites, foundation, both], { ...noDiscoveryFilters, lanes: ["coupling"] });
    expect(got.map((i) => i.doi)).toEqual(["c"]);
    const legacy = filterDiscoveries([cites, foundation], { ...noDiscoveryFilters, lanes: ["cites"] });
    expect(legacy.map((i) => i.doi)).toEqual(["a"]);
    expect(hasActiveFilters({ ...noDiscoveryFilters, lanes: ["related"] })).toBe(true);
  });

  it("describes each lane's tie in its own direction", () => {
    expect(laneTieText(cites)).toBe("Cites 2 papers in this collection");
    expect(laneTieText(foundation)).toBe("Cited by 2 papers in this collection");
    expect(laneTieText({ ...base, doi: "d", lane: "coupling", strength: 5 })).toBe(
      "Shares 5 references with 2 papers in this collection"
    );
    expect(laneSeedHeading(foundation)).toBe("Cited by");
    expect(laneSeedHeading(cites)).toBe("Builds on");
  });

  it("treats a collection only other lanes found for as ready", () => {
    const c = { name: "X", documents: 3, with_citations: 0, candidates: 0, updated_at: "", other_candidates: 4 };
    expect(collectionState(c)).toBe("ready");
    expect(collectionHeadline(c)).toBe("4 related papers");
    expect(collectionHint({ ...c, candidates: 2 })).toBe("and 4 more related to it");
  });
});

describe("semantic similarity", () => {
  it("sorts by similarity, papers without a vector last", () => {
    const got = sortDiscoveries(
      [
        item({ doi: "none", similarity: -1, score: 99 }),
        item({ doi: "low", similarity: 0.2 }),
        item({ doi: "absent" }),
        item({ doi: "high", similarity: 0.8 }),
      ],
      "similar"
    );
    expect(got.map((i) => i.doi)).toEqual(["high", "low", "none", "absent"]);
  });

  it("knows when a feed has similarities at all", () => {
    expect(feedHasSimilarity([item(), item({ similarity: -1 })])).toBe(false);
    expect(feedHasSimilarity([item(), item({ similarity: 0 })])).toBe(true);
  });

  it("phrases the meter from the feed position", () => {
    expect(similarityMeter(item({ similarity: 0.6, similarity_rank: 0.92 }))).toEqual({
      value: 0.92,
      label: "Very close to this collection's subject (closer than 92% of this feed)",
    });
    expect(similarityMeter(item({ similarity: 0.3, similarity_rank: 0.05 }))?.label).toBe(
      "Further from this collection's subject than most of this feed"
    );
    expect(similarityMeter(item({ similarity: 0.6, similarity_rank: -1 }))).toBeNull();
    expect(similarityMeter(item({ similarity_rank: 0.5 }))).toBeNull();
  });
});

describe("topic watches", () => {
  const watch = item({ doi: "w", lane: "watch", lanes: ["watch"], overlap: 0, seeds: [], watches: ["scene graphs", "3D grounding", "point clouds"] });

  it("names the watch a row matched", () => {
    expect(laneTieText(watch)).toBe("Matches your topic watch “scene graphs”, “3D grounding” and 1 more");
    expect(laneSeedHeading(watch)).toBe("Watched for");
  });

  it("filters on the watch lane and searches its queries", () => {
    expect(filterDiscoveries([item(), watch], { ...noDiscoveryFilters, lanes: ["watch"] }).map((i) => i.doi)).toEqual(["w"]);
    expect(filterDiscoveries([item(), watch], { ...noDiscoveryFilters, query: "grounding" }).map((i) => i.doi)).toEqual(["w"]);
  });
});

describe("Discovery's counts say what they count", () => {
  it("counts the related papers of a collection nothing cites yet", () => {
    expect(collectionCount(collection({ candidates: 975 }))).toBe(975);
    expect(collectionCount(collection({ candidates: 0, other_candidates: 4 }))).toBe(4);
    expect(collectionCount(collection({ candidates: 0, other_candidates: 0 }))).toBe(0);
  });

  it("explains a row's number, or why it has none", () => {
    expect(collectionRowTitle(collection({ name: "Classics", candidates: 975 })))
      .toBe("Classics: 975 papers outside your library cite it. Its feed shows the ones most closely tied to it.");
    expect(collectionRowTitle(collection({ name: "Local", documents: 3, with_citations: 0, candidates: 0 })))
      .toMatch(/^Local: Looking up citations\. Citation data for these 3 papers/);
  });

  it("finds the library's collections discovery has no row for", () => {
    const rows = [collection({ name: "Classics" }), collection({ name: "" })];
    expect(collectionsWithoutDiscovery(["Classics", "test", "Old"], rows, new Set(["Old"]))).toEqual(["test"]);
  });

  it("labels the feed's count against the feed", () => {
    expect(feedCountLabel(0, 0, false)).toBe("No new papers");
    expect(feedCountLabel(120, 120, false)).toBe("120 papers");
    expect(feedCountLabel(12, 120, true)).toBe("12 top picks · 108 more");
    expect(feedCountLabel(40, 120, false)).toBe("40 of 120");
  });

  it("ties the feed to the sidebar's number only when the feed is a cut of it", () => {
    expect(feedPoolTitle(120, 975)).toContain("975 papers outside your library cite this collection");
    expect(feedPoolTitle(40, 40)).toBe("");
  });
});
