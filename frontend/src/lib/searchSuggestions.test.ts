import { describe, it, expect } from "vitest";
import { filterSuggestions } from "./searchSuggestions";
import type { SharedCollection } from "./sharing";

const tags = [
  { id: "t1", name: "to-read", color: "#f00" },
  { id: "t2", name: "Transformers", color: "#0f0" },
  { id: "t3", name: "survey", color: "#00f" },
];
const collections = ["Thesis", "Thesis/Related Work", "Teaching", "Transformers"];
const shared: SharedCollection[] = [{
  id: "s1", name: "Lab", owner_id: "u", owner_name: "", owner_avatar: "", permission: "read", document_count: 0,
  children: [{ id: "s2", name: "Drafts", parent_id: "s1", owner_id: "u", owner_name: "", owner_avatar: "", permission: "read", document_count: 0 }],
}];

const labels = (q: string, extra = {}) =>
  filterSuggestions(q, { collections, tags, sharedCollections: shared, ...extra }).map((s) => `${s.kind}:${s.label}`);

describe("filterSuggestions", () => {
  it("offers nothing for an empty query", () => {
    expect(labels("")).toEqual([]);
    expect(labels("   ")).toEqual([]);
  });

  it("matches a collection by its own name, not its path", () => {
    expect(labels("related")).toEqual(["collection:Thesis/Related Work"]);
    expect(labels("the")).toEqual(["collection:Thesis"]);
  });

  it("puts better matches first, collections before tags on a tie", () => {
    expect(labels("transformers")).toEqual(["collection:Transformers", "tag:Transformers"]);
    expect(labels("t").length).toBe(0);
    expect(labels("su")).toEqual(["tag:survey"]);
    expect(labels("read")).toEqual(["tag:to-read"]);
  });

  it("labels nested shared collections with their path", () => {
    expect(filterSuggestions("drafts", { collections, tags, sharedCollections: shared })).toEqual([
      { kind: "collection", value: "shared:s2", label: "Lab/Drafts" },
    ]);
  });

  it("leaves out what is already applied", () => {
    expect(labels("transformers", { activeCollection: "Transformers", activeTags: ["t2"] })).toEqual([]);
  });

  it("offers a one-letter name only when it is the whole name", () => {
    expect(filterSuggestions("x", { collections: ["X", "Xylophone"], tags: [] }).map((s) => s.value)).toEqual(["X"]);
  });
});
