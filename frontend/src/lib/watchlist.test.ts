import { describe, expect, it } from "vitest";
import {
  NO_WATCH_FILTERS, filterWatchlist, groupWatchlist, parseWatchLocation, sortWatchlist, watchItemCollection,
  watchItemVerdictCollections, watchStatus, watchesUrl, foundAgo,
  type WatchlistItem, type WatchlistWatch,
} from "./watchlist";

const NOW = Date.parse("2026-11-25T12:00:00Z");
const ago = (days: number) => new Date(NOW - days * 86_400_000).toISOString();

const item = (doi: string, over: Partial<WatchlistItem> = {}): WatchlistItem => ({
  doi, title: `Paper ${doi}`, authors: "A. Author", pub_year: "2026", pub_date: "", venue: "", venue_type: "",
  cited_by: -1, first_seen_at: ago(1), sources: [], is_new: false, ...over,
});

const topic = (id: number, collection: string, query = "scene graphs") =>
  ({ kind: "topic" as const, watch_id: id, query, collection });
const author = (id: string, collection: string | null = null, name = "Ada Author") =>
  ({ kind: "author" as const, author_id: id, name, collection });

const ITEMS = [
  item("10/a", { sources: [topic(1, "Robotics")], is_new: true, first_seen_at: ago(0.5), cited_by: 3, pub_date: "2026-11-01" }),
  item("10/b", { sources: [author("A1")], first_seen_at: ago(10), cited_by: 40, pub_date: "2026-06-01" }),
  item("10/c", { sources: [topic(2, ""), author("A2")], first_seen_at: ago(40), title: "Émile's résumé parser", pub_year: "2025" }),
];

describe("filterWatchlist", () => {
  const dois = (f: Partial<typeof NO_WATCH_FILTERS>) =>
    filterWatchlist(ITEMS, { ...NO_WATCH_FILTERS, ...f }).map((i) => i.doi);

  it("narrows by topic, author and a topic's collection", () => {
    expect(dois({})).toEqual(["10/a", "10/b", "10/c"]);
    expect(dois({ topic: 2 })).toEqual(["10/c"]);
    expect(dois({ author: "A1" })).toEqual(["10/b"]);
    expect(dois({ collection: "" })).toEqual(["10/c"]);
    expect(dois({ collection: "Robotics" })).toEqual(["10/a"]);
  });

  it("searches titles, people and the watch's own words, ignoring accents", () => {
    expect(dois({ query: "emile resume" })).toEqual(["10/c"]);
    expect(dois({ query: "scene" })).toEqual(["10/a", "10/c"]);
    expect(dois({ query: "ada" })).toEqual(["10/b", "10/c"]);
    expect(dois({ query: "nothing here" })).toEqual([]);
  });
});

describe("sortWatchlist and groupWatchlist", () => {
  it("orders by when found, publication and citations", () => {
    expect(sortWatchlist(ITEMS, "found").map((i) => i.doi)).toEqual(["10/a", "10/b", "10/c"]);
    expect(sortWatchlist(ITEMS, "published").map((i) => i.doi)).toEqual(["10/a", "10/b", "10/c"]);
    expect(sortWatchlist(ITEMS, "cited").map((i) => i.doi)).toEqual(["10/b", "10/a", "10/c"]);
  });

  it("cuts the list at the previous visit only in found order", () => {
    const groups = groupWatchlist(sortWatchlist(ITEMS, "found"), "found");
    expect(groups.map((g) => [g.key, g.items.length])).toEqual([["new", 1], ["earlier", 2]]);
    expect(groupWatchlist(sortWatchlist(ITEMS, "cited"), "cited")).toHaveLength(1);
    expect(groupWatchlist(ITEMS.slice(1), "found")[0].label).toBe("");
    expect(groupWatchlist([], "found")).toEqual([]);
  });

  it("draws no line over a list that is all new", () => {
    const fresh = [ITEMS[0], item("10/d", { is_new: true })];
    expect(groupWatchlist(fresh, "found")).toEqual([{ key: "new", label: "", items: fresh }]);
    // Older papers past the shown page still get their heading.
    expect(groupWatchlist(fresh, "found", true).map((g) => g.label)).toEqual(["New since your last visit"]);
  });
});

describe("where a paper belongs", () => {
  it("files on the topic's collection; an author's paper alone is unfiled", () => {
    expect(watchItemCollection(ITEMS[0])).toBe("Robotics");
    expect(watchItemCollection(ITEMS[1])).toBe("");
    // A follow made from a collection before follows were unscoped still files nowhere.
    expect(watchItemCollection(item("x", { sources: [author("A2", "NLP")] }))).toBe("");
    const both = item("y", { sources: [topic(1, "Robotics"), topic(2, "NLP"), author("A1")] });
    expect(watchItemCollection(both)).toBe("Robotics");
    expect(watchItemCollection(both, { collection: "NLP" })).toBe("NLP");
    expect(watchItemCollection(both, { collection: "Elsewhere" })).toBe("Robotics");
  });

  it("records a verdict against every watch's collection", () => {
    expect(watchItemVerdictCollections(item("x", { sources: [topic(1, "A"), topic(2, "B"), topic(3, "A"), author("A1", "C")] }))).toEqual(["A", "B"]);
    expect(watchItemVerdictCollections(ITEMS[1])).toEqual([""]);
    expect(watchItemVerdictCollections(item("x", { sources: [author("A2", "NLP")] }))).toEqual([""]);
  });
});

describe("watchStatus", () => {
  const w = (over: Partial<WatchlistWatch>): WatchlistWatch => ({
    id: 1, collection: "Robotics", query: "q", created_at: ago(3), checked_at: ago(0.2), paused: false, matches: 0, new: 0, ...over,
  });
  const known = new Set(["Robotics"]);
  it("reports the thing most worth hearing", () => {
    expect(watchStatus(w({}), known)).toBe("ok");
    expect(watchStatus(w({ checked_at: undefined }), known)).toBe("pending");
    expect(watchStatus(w({ last_error: "boom" }), known)).toBe("error");
    expect(watchStatus(w({ collection: "Gone" }), known)).toBe("orphaned");
    expect(watchStatus(w({ collection: "Gone", paused: true }), known)).toBe("paused");
    // Until the collections are known, nothing is accused of being orphaned.
    expect(watchStatus(w({ collection: "Gone" }), null)).toBe("ok");
  });
});

describe("the page's address", () => {
  it("round-trips a location", () => {
    const url = watchesUrl({ view: "topics", topic: 7, collection: "", q: "scene graphs", sort: "cited" });
    expect(url).toBe("/library/watches?view=topics&topic=7&collection=&q=scene+graphs&sort=cited");
    expect(parseWatchLocation(new URLSearchParams(url.split("?")[1]))).toEqual({
      view: "topics", topic: 7, author: null, collection: "", q: "scene graphs", sort: "cited", compose: false,
    });
    // The defaults stay out of the address.
    expect(watchesUrl({ view: "new", q: "", sort: "found" })).toBe("/library/watches");
    expect(watchesUrl()).toBe("/library/watches");
  });

  it("ignores what it does not understand", () => {
    expect(parseWatchLocation(new URLSearchParams("view=nope&topic=x&sort=decade&author=a55"))).toEqual({
      view: "new", topic: null, author: "A55", collection: null, q: "", sort: "found", compose: false,
    });
  });
});

describe("relative times", () => {
  it("words a find", () => {
    expect(foundAgo(ago(0.3), NOW)).toBe("Found today");
    expect(foundAgo(ago(4), NOW)).toBe("Found 4 days ago");
    expect(foundAgo(ago(65), NOW)).toBe("Found 2 months ago");
  });
});
