import { describe, expect, it } from "vitest";
import {
  docSearchScore,
  EMPTY_SCOPE,
  buildPickerItems,
  chatScopeLabel,
  collectionCounts,
  scopeDocCount,
  scopeSummary,
  shortDocTitle,
  suggestScope,
  toggleCollection,
  toggleDoc,
  type ScopeDoc,
  type ScopeSources,
} from "./chatScope";

const doc = (id: string, title: string, collection: string, created = "2026-01-01"): ScopeDoc => ({
  id, description: title, file_name: `${id}.pdf`, authors: "Doe, Roe", pub_year: "2020", collection, created_at: created,
});

const sources: ScopeSources = {
  collections: ["ML", "ML/Transformers", "ML/Diffusion", "Security", "Reading group/Week 1", "Reading group"],
  shared: [{ key: "shared:s1", label: "Lab reading", owner: "Prof", count: 7 }],
  docs: [
    doc("a", "Attention Is All You Need", "ML/Transformers", "2026-03-01"),
    doc("b", "FlashAttention: Fast Exact Attention", "ML/Transformers", "2026-02-01"),
    doc("c", "Denoising Diffusion Probabilistic Models", "ML/Diffusion"),
    doc("d", "Spectre Attacks", "Security"),
  ],
};

describe("toggleCollection", () => {
  it("drops nested collections and contained papers that the new one implies", () => {
    let s = toggleCollection(EMPTY_SCOPE, "ML/Transformers");
    s = toggleDoc(s, "c");
    s = toggleDoc(s, "d");
    s = toggleCollection(s, "ML", sources.docs);
    expect(s).toEqual({ collections: ["ML"], docIds: ["d"] });
  });

  it("ignores a collection already included through its parent", () => {
    const s = toggleCollection({ collections: ["ML"], docIds: [] }, "ML/Diffusion");
    expect(s.collections).toEqual(["ML"]);
  });

  it("searches a shared collection on its own", () => {
    const own = { collections: ["ML"], docIds: ["d"] };
    const shared = toggleCollection(own, "shared:s1");
    expect(shared).toEqual({ collections: ["shared:s1"], docIds: [] });
    expect(toggleCollection(shared, "Security").collections).toEqual(["Security"]);
    expect(toggleDoc(shared, "a")).toEqual({ collections: [], docIds: ["a"] });
  });

  it("removes a selected collection", () => {
    expect(toggleCollection({ collections: ["ML", "Security"], docIds: [] }, "ML").collections).toEqual(["Security"]);
  });
});

describe("counts and summaries", () => {
  it("counts a subtree once per paper", () => {
    const counts = collectionCounts(sources);
    expect(counts.get("ML")).toBe(3);
    expect(counts.get("ML/Transformers")).toBe(2);
  });

  it("counts the union of collections and papers", () => {
    expect(scopeDocCount(EMPTY_SCOPE, sources)).toBe(4);
    expect(scopeDocCount({ collections: ["ML/Transformers"], docIds: ["a", "d"] }, sources)).toBe(3);
    expect(scopeDocCount({ collections: ["shared:s1"], docIds: [] }, sources)).toBe(7);
  });

  it("names the scope", () => {
    expect(scopeSummary(EMPTY_SCOPE, sources)).toBe("All papers");
    expect(scopeSummary({ collections: ["ML/Transformers"], docIds: [] }, sources)).toBe("Transformers");
    expect(scopeSummary({ collections: [], docIds: ["c"] }, sources)).toBe("Denoising Diffusion Probabilistic Models");
    expect(scopeSummary({ collections: ["ML"], docIds: ["d", "a"] }, sources)).toBe("1 collection + 2 papers");
  });
});

describe("buildPickerItems", () => {
  it("shows the collapsed tree, shared and recent papers when idle", () => {
    const items = buildPickerItems("", sources, new Set());
    const keys = items.map((i) => i.key);
    expect(keys).toContain("ML");
    expect(keys).not.toContain("ML/Transformers");
    expect(keys).toContain("shared:s1");
    expect(keys.indexOf("a")).toBeLessThan(keys.indexOf("b"));
  });

  it("reveals children of an expanded collection", () => {
    const keys = buildPickerItems("", sources, new Set(["ML"])).map((i) => i.key);
    expect(keys.slice(keys.indexOf("ML") + 1, keys.indexOf("ML") + 3)).toEqual(["ML/Diffusion", "ML/Transformers"]);
  });

  it("flattens matches with their parent as context", () => {
    const items = buildPickerItems("week", sources, new Set());
    const week = items.find((i) => i.key === "Reading group/Week 1");
    expect(week).toMatchObject({ kind: "collection", label: "Week 1", context: "Reading group" });
  });

  it("finds papers by title", () => {
    const keys = buildPickerItems("flash", sources, new Set()).map((i) => i.key);
    expect(keys).toContain("b");
    expect(keys).not.toContain("c");
  });
});

describe("suggestScope", () => {
  it("suggests a collection named in the question", () => {
    const s = suggestScope("How do diffusion models generate images?", sources, EMPTY_SCOPE);
    expect(s[0]).toMatchObject({ kind: "collection", key: "ML/Diffusion" });
  });

  it("suggests a paper whose title the question names", () => {
    const s = suggestScope("Why is FlashAttention fast?", sources, EMPTY_SCOPE);
    expect(s.map((x) => x.key)).toContain("b");
  });

  it("does not suggest what the scope already covers", () => {
    const s = suggestScope("How do diffusion models work?", sources, { collections: ["ML"], docIds: [] });
    expect(s).toEqual([]);
  });

  it("stays quiet on generic questions", () => {
    expect(suggestScope("What are the main findings?", sources, EMPTY_SCOPE)).toEqual([]);
  });
});

describe("buildPickerItems with a selection", () => {
  it("lists picked papers before recent ones", () => {
    const keys = buildPickerItems("", sources, new Set(), { collections: [], docIds: ["d"] })
      .filter((i) => i.kind === "doc")
      .map((i) => i.key);
    expect(keys[0]).toBe("d");
    expect(keys.filter((k) => k === "d")).toHaveLength(1);
  });
});

describe("shortDocTitle", () => {
  it("uses the part before a colon", () => {
    expect(shortDocTitle({ description: "FlashAttention: Fast Exact Attention", file_name: "" })).toBe("FlashAttention");
  });
  it("keeps short titles whole and trims long ones", () => {
    expect(shortDocTitle({ description: "Spectre Attacks", file_name: "" })).toBe("Spectre Attacks");
    expect(shortDocTitle({ description: "Denoising Diffusion Probabilistic Models for Image Synthesis at Scale", file_name: "" }))
      .toBe("Denoising Diffusion Probabilistic Models for…");
  });
});

describe("suggestScope de-duplication", () => {
  it("does not offer a paper inside a collection it also offers", () => {
    const s = suggestScope("How do denoising diffusion probabilistic models work?", sources, EMPTY_SCOPE);
    expect(s.map((x) => x.key)).toEqual(["ML/Diffusion"]);
  });
});

describe("chatScopeLabel", () => {
  it("is absent for the whole library and names a set by its first few members", () => {
    expect(chatScopeLabel(EMPTY_SCOPE, sources)).toBeUndefined();
    expect(chatScopeLabel({ collections: [], docIds: ["c"] }, sources)).toBe("Denoising Diffusion Probabilistic Models");
    expect(chatScopeLabel({ collections: ["ML/Diffusion"], docIds: ["a", "b", "d"] }, sources))
      .toBe("1 collection + 3 papers: Diffusion · Attention Is All You Need · FlashAttention +1");
  });
});

describe("docSearchScore", () => {
  const doc = (description: string, authors = "", pub_year = "") =>
    ({ id: "x", description, file_name: "", authors, pub_year, collection: "", created_at: "" });

  it("finds a paper by its initials or a skeleton of a title word", () => {
    expect(docSearchScore("dpr", doc("Dense Passage Retrieval for Open-Domain QA"))).toBeGreaterThan(0);
    expect(docSearchScore("rtrv", doc("Dense Passage Retrieval"))).toBeGreaterThan(0);
  });

  it("finds a paper by author and year together", () => {
    expect(docSearchScore("khattab 2020", doc("ColBERT", "Khattab, Zaharia", "2020"))).toBeGreaterThan(0);
    expect(docSearchScore("khattab 2021", doc("ColBERT", "Khattab, Zaharia", "2020"))).toBe(0);
  });

  it("ranks a title hit above an initials hit", () => {
    const title = docSearchScore("rag", doc("Self-RAG: Learning to Retrieve"));
    const init = docSearchScore("rag", doc("Retrieval Augmented Generation"));
    expect(title).toBeGreaterThan(init);
    expect(init).toBeGreaterThan(0);
  });
});

describe("buildPickerItems search", () => {
  const sources = {
    collections: ["IR/RAG", "ML/Reasoning"],
    shared: [],
    docs: [
      { id: "a", description: "Self-RAG: Learning to Retrieve", file_name: "", authors: "", collection: "IR/RAG", created_at: "" },
      { id: "b", description: "Chain-of-Thought Prompting Elicits Reasoning", file_name: "", authors: "", collection: "ML/Reasoning", created_at: "" },
    ],
  };

  it("drops skeleton matches when there is a real hit", () => {
    const keys = buildPickerItems("rag", sources, new Set()).map((i) => i.key);
    expect(keys).toContain("IR/RAG");
    expect(keys).toContain("a");
    expect(keys).not.toContain("ML/Reasoning");
    expect(keys).not.toContain("b");
  });

  it("falls back to skeleton matches when nothing else matches", () => {
    const keys = buildPickerItems("rsng", sources, new Set()).map((i) => i.key);
    expect(keys).toContain("ML/Reasoning");
  });
});
