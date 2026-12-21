import { describe, expect, it } from "vitest";
import {
  authorKey,
  bridgePairs,
  buildAdjacency,
  buildFeedGraph,
  buildGraphView,
  commonNeighbours,
  findFindings,
  isLit,
  mergeGraph,
  neighbourhood,
  nodeAuthors,
  nodeDetail,
  nodesByAuthor,
  nodeTier,
  pathLinkKeys,
  searchNodes,
  shortestPath,
  structureKey,
  yearOf,
  type PaperGraphNode,
  type PaperGraphResponse,
} from "./paperGraph";

function paper(id: string, over: Partial<PaperGraphNode> = {}): PaperGraphNode {
  return {
    id,
    title: `Paper ${id}`,
    in_library: true,
    collection: "Robotics",
    cited_by: 0,
    ...over,
  };
}

function citer(id: string, over: Partial<PaperGraphNode> = {}): PaperGraphNode {
  return {
    id,
    title: `Outside ${id}`,
    in_library: false,
    collection: "",
    cited_by: 0,
    ...over,
  };
}

function response(over: Partial<PaperGraphResponse> = {}): PaperGraphResponse {
  return { nodes: [], links: [], citer_cap: 12, ...over };
}

const label = (name: string) => (name === "" ? "Unfiled papers" : name);

describe("buildGraphView", () => {
  it("counts the citations it actually drew", () => {
    const view = buildGraphView(response({
      nodes: [paper("a"), paper("b"), citer("doi:1")],
      links: [{ source: "b", target: "a" }, { source: "doi:1", target: "a" }],
    }));

    const a = view.nodes.find((n) => n.id === "a")!;
    expect(a.drawn).toBe(2);
  });

  it("reports the citers the cap kept off the canvas", () => {
    const view = buildGraphView(response({
      nodes: [paper("a", { cited_by: 900 }), citer("doi:1")],
      links: [{ source: "doi:1", target: "a" }],
    }));

    const a = view.nodes.find((n) => n.id === "a")!;
    expect(a.cited_by).toBe(900);
    expect(a.drawn).toBe(1);
    expect(a.hidden).toBe(899);
  });

  it("never reports a negative hidden count", () => {
    // In-library citations can outnumber what the citer cache knew about, so
    // drawn edges can legitimately exceed cited_by.
    const view = buildGraphView(response({
      nodes: [paper("a", { cited_by: 0 }), paper("b"), paper("c")],
      links: [{ source: "b", target: "a" }, { source: "c", target: "a" }],
    }));

    expect(view.nodes.find((n) => n.id === "a")!.hidden).toBe(0);
  });

  it("drops links whose ends are not both on the map", () => {
    const view = buildGraphView(response({
      nodes: [paper("a")],
      links: [{ source: "ghost", target: "a" }, { source: "a", target: "ghost" }],
    }));

    expect(view.links).toEqual([]);
    expect(view.nodes.find((n) => n.id === "a")!.drawn).toBe(0);
  });

  it("carries the cap through", () => {
    expect(buildGraphView(response({ citer_cap: 40 })).citerCap).toBe(40);
  });
});

describe("isLit", () => {
  const robot = { in_library: true, collection: "Robotics" };
  const vision = { in_library: true, collection: "Vision" };
  const unfiled = { in_library: true, collection: "" };
  const outside = { in_library: false, collection: "" };

  it("lights everything when nothing is being pointed at", () => {
    for (const n of [robot, vision, unfiled, outside]) {
      expect(isLit(n, null)).toBe(true);
    }
  });

  it("lights only the collection being pointed at", () => {
    expect(isLit(robot, "Robotics")).toBe(true);
    expect(isLit(vision, "Robotics")).toBe(false);
    expect(isLit(outside, "Robotics")).toBe(false);
  });

  it("treats the unfiled bucket as a collection of its own", () => {
    // Its name is the empty string, which must not be confused with "no
    // collection is being pointed at".
    expect(isLit(unfiled, "")).toBe(true);
    expect(isLit(robot, "")).toBe(false);
    expect(isLit(outside, "")).toBe(false);
  });

  it("lights a paper for every collection it is filed under", () => {
    const both = { in_library: true, collection: "Vision", collections: ["Vision", "Reading"] };
    expect(isLit(both, "Reading")).toBe(true);
    expect(isLit(both, "Vision")).toBe(true);
    expect(isLit(both, "Robotics")).toBe(false);
  });
});

describe("nodeDetail", () => {
  const view = (resp: PaperGraphResponse) => buildGraphView(resp);

  it("names the collection, the year and the citation count", () => {
    const v = view(response({
      nodes: [paper("a", { collection: "Robotics", year: "2021", cited_by: 2 }), citer("doi:1"), citer("doi:2")],
      links: [{ source: "doi:1", target: "a" }, { source: "doi:2", target: "a" }],
    }));
    const a = v.nodes.find((n) => n.id === "a")!;
    // Everything it is cited by is on the canvas, so nothing is owed to the
    // reader about a cap.
    expect(nodeDetail(a, label)).toBe("Robotics · 2021 · cited by 2 papers");
  });

  it("says so when the cap left citers undrawn", () => {
    const v = view(response({
      nodes: [paper("a", { cited_by: 1200 }), citer("doi:1")],
      links: [{ source: "doi:1", target: "a" }],
    }));
    const a = v.nodes.find((n) => n.id === "a")!;
    expect(nodeDetail(a, label)).toContain("1,199 not drawn");
  });

  it("gives a library paper its own citation count, with what the map drew", () => {
    const v = view(response({
      nodes: [paper("a", { cited_by: 131, citations: 187 }), citer("doi:1"), citer("doi:2")],
      links: [{ source: "doi:1", target: "a" }, { source: "doi:2", target: "a" }],
    }));
    const a = v.nodes.find((n) => n.id === "a")!;
    expect(nodeDetail(a, label)).toContain("cited by 187 papers · 2 on the map");
    expect(nodeDetail(a, label)).not.toContain("131");
  });

  it("gives the unfiled bucket its display name", () => {
    const v = view(response({ nodes: [paper("a", { collection: "" })] }));
    expect(nodeDetail(v.nodes[0], label)).toContain("Unfiled papers");
  });

  it("describes an outside paper by its reach into the library", () => {
    const v = view(response({
      nodes: [paper("a"), paper("b"), citer("doi:1", { year: "2024" })],
      links: [{ source: "doi:1", target: "a" }, { source: "doi:1", target: "b" }],
    }));
    const c = v.nodes.find((n) => n.id === "doi:1")!;
    expect(nodeDetail(c, label)).toBe("Not in your library · 2024 · cites 2 papers of yours");
  });

  it("uses the singular for one of everything", () => {
    const v = view(response({
      nodes: [paper("a", { cited_by: 1 }), citer("doi:1")],
      links: [{ source: "doi:1", target: "a" }],
    }));
    expect(nodeDetail(v.nodes.find((n) => n.id === "a")!, label)).toContain("cited by 1 paper");
    expect(nodeDetail(v.nodes.find((n) => n.id === "doi:1")!, label)).toContain("cites 1 paper of yours");
  });

  it("leaves out what it does not know", () => {
    const v = view(response({ nodes: [citer("doi:1")] }));
    expect(nodeDetail(v.nodes[0], label)).toBe("Not in your library");
  });
});

describe("node kinds and reach", () => {
  it("tells a citer from a reference the library leans on", () => {
    const v = buildGraphView(response({
      nodes: [paper("a"), paper("b"), citer("doi:new"), citer("doi:old")],
      links: [
        { source: "doi:new", target: "a" },
        { source: "a", target: "doi:old" },
        { source: "b", target: "doi:old" },
      ],
    }));
    const kind = (id: string) => v.nodes.find((n) => n.id === id)!.kind;
    expect(kind("a")).toBe("library");
    expect(kind("doi:new")).toBe("citer");
    expect(kind("doi:old")).toBe("foundation");
    expect(nodeDetail(v.nodes.find((n) => n.id === "doi:old")!, label))
      .toBe("Not in your library · cited by 2 papers of yours");
  });

  it("prefers the server's uncapped reach to the edges it drew", () => {
    const v = buildGraphView(response({
      nodes: [paper("a"), citer("doi:1", { reach: 9 })],
      links: [{ source: "doi:1", target: "a" }],
    }));
    const c = v.nodes.find((n) => n.id === "doi:1")!;
    expect(c.reach).toBe(9);
    expect(nodeDetail(c, label)).toContain("cites 9 papers of yours");
  });
});

describe("nodeTier", () => {
  it("steps outside papers up by how much of the library they touch", () => {
    expect(nodeTier({ kind: "citer", reach: 1, drawn: 0 })).toBe(0);
    expect(nodeTier({ kind: "citer", reach: 2, drawn: 0 })).toBe(1);
    expect(nodeTier({ kind: "citer", reach: 4, drawn: 0 })).toBe(2);
    expect(nodeTier({ kind: "foundation", reach: 0, drawn: 5 })).toBe(2);
  });

  it("never sizes the reader's own papers by citation count", () => {
    expect(nodeTier({ kind: "library", reach: 0, drawn: 0 })).toBe(1);
    expect(nodeTier({ kind: "library", reach: 0, drawn: 900 })).toBe(1);
  });
});

describe("neighbourhood", () => {
  it("is a paper and everything one citation away, in both directions", () => {
    const v = buildGraphView(response({
      nodes: [paper("a"), paper("b"), paper("c"), citer("doi:1")],
      links: [{ source: "a", target: "b" }, { source: "doi:1", target: "a" }],
    }));
    const adj = buildAdjacency(v);
    expect([...neighbourhood(adj, "a")].sort()).toEqual(["a", "b", "doi:1"]);
    expect([...neighbourhood(adj, "c")]).toEqual(["c"]);
    expect(adj.get("a")).toEqual({ cites: ["b"], citedBy: ["doi:1"] });
  });
});

describe("findFindings", () => {
  const v = buildGraphView(response({
    nodes: [
      paper("r1", { collection: "Robotics", cited_by: 40 }),
      paper("r2", { collection: "Robotics", cited_by: 3 }),
      paper("e1", { collection: "Ethics", cited_by: 0 }),
      paper("alone", { collection: "Ethics" }),
      citer("doi:bridge"),
      citer("doi:local"),
      citer("doi:classic"),
    ],
    links: [
      { source: "doi:bridge", target: "r1" },
      { source: "doi:bridge", target: "e1" },
      { source: "doi:local", target: "r1" },
      { source: "doi:local", target: "r2" },
      { source: "r1", target: "doi:classic" },
      { source: "e1", target: "doi:classic" },
    ],
  }));
  const by = Object.fromEntries(findFindings(v).map((f) => [f.key, f.ids]));

  it("finds outside papers spanning collections, and only those", () => {
    expect(by.bridges).toEqual(["doi:bridge"]);
  });

  it("ranks the reader's most cited papers", () => {
    expect(by["built-on"]).toEqual(["r1", "r2"]);
  });

  it("names the references the library leans on", () => {
    expect(by.foundations).toEqual(["doi:classic"]);
  });

  it("names the papers with no links at all", () => {
    expect(by.isolated).toEqual(["alone"]);
  });

  it("offers nothing where there is nothing to point at", () => {
    const empty = buildGraphView(response({ nodes: [paper("a"), paper("b")] }));
    expect(findFindings(empty)).toEqual([]);
  });
});

describe("searchNodes", () => {
  const v = buildGraphView(response({
    nodes: [
      paper("a", { title: "Attention is all you need", year: "2017" }),
      citer("doi:10.1/x", { title: "Attention revisited", authors: "Ada Lovelace", doi: "10.1/x" }),
      paper("b", { title: "Something else" }),
    ],
  }));

  it("needs every word, and looks in authors, year and DOI too", () => {
    expect(searchNodes(v.nodes, "attention 2017").map((n) => n.id)).toEqual(["a"]);
    expect(searchNodes(v.nodes, "lovelace").map((n) => n.id)).toEqual(["doi:10.1/x"]);
    expect(searchNodes(v.nodes, "10.1/x").map((n) => n.id)).toEqual(["doi:10.1/x"]);
  });

  it("puts the reader's own papers first", () => {
    expect(searchNodes(v.nodes, "attention").map((n) => n.id)).toEqual(["a", "doi:10.1/x"]);
  });

  it("finds nothing for an empty query", () => {
    expect(searchNodes(v.nodes, "  ")).toEqual([]);
  });
});

describe("buildFeedGraph", () => {
  const item = (doi: string, seeds: string[], reason?: string) => ({
    doi, title: `T ${doi}`, authors: "", pub_year: "2024", venue: "",
    seeds: seeds.map((s) => ({ doc_id: s, title: `Seed ${s}` })),
    overlap: seeds.length, reason,
  });

  it("draws each recommendation and the papers it builds on, once each", () => {
    const g = buildFeedGraph([item("10.1/A", ["s1", "s2"], "Because."), item("10.1/b", ["s1"])], "Robotics");
    const v = buildGraphView(g);
    expect(v.nodes.map((n) => n.id).sort()).toEqual(["doi:10.1/a", "doi:10.1/b", "s1", "s2"]);
    expect(v.links).toHaveLength(3);
    const a = v.nodes.find((n) => n.id === "doi:10.1/a")!;
    expect(a.pick).toBe(true);
    expect(a.reach).toBe(2);
    const s1 = v.nodes.find((n) => n.id === "s1")!;
    expect(s1.collection).toBe("Robotics");
    expect(s1.cited_by).toBe(2);
    expect(s1.hidden).toBe(0);
  });
});

describe("structureKey", () => {
  it("ignores everything that is only paint", () => {
    const a = buildGraphView(response({ nodes: [paper("a"), citer("doi:1")], links: [{ source: "doi:1", target: "a" }] }));
    const b = buildGraphView(response({
      nodes: [paper("a", { title: "Renamed" }), citer("doi:1", { pick: true })],
      links: [{ source: "doi:1", target: "a" }],
    }));
    const c = buildGraphView(response({ nodes: [paper("a")] }));
    expect(structureKey(a)).toBe(structureKey(b));
    expect(structureKey(a)).not.toBe(structureKey(c));
  });
});

describe("yearOf", () => {
  it("reads a year and refuses anything that is not one", () => {
    expect(yearOf({ year: "2019" })).toBe(2019);
    expect(yearOf({ year: "" })).toBeNull();
    expect(yearOf({})).toBeNull();
    expect(yearOf({ year: "n.d." })).toBeNull();
  });
});

describe("nodeTier by citations", () => {
  it("sizes an outside paper by how often it is itself cited", () => {
    expect(nodeTier({ kind: "citer", reach: 9, drawn: 0, citations: 3 }, "citations")).toBe(0);
    expect(nodeTier({ kind: "citer", reach: 1, drawn: 0, citations: 40 }, "citations")).toBe(1);
    expect(nodeTier({ kind: "citer", reach: 1, drawn: 0, citations: 4000 }, "citations")).toBe(2);
  });

  it("draws a paper nobody has looked up small rather than guessing", () => {
    expect(nodeTier({ kind: "citer", reach: 9, drawn: 0 }, "citations")).toBe(0);
  });

  it("sizes the reader's own papers too, by the papers known to cite them", () => {
    expect(nodeTier({ kind: "library", reach: 0, drawn: 0, cited_by: 900 }, "citations")).toBe(2);
    expect(nodeTier({ kind: "library", reach: 0, drawn: 0, cited_by: 2 }, "citations")).toBe(0);
  });
});

describe("status and citations on a hover", () => {
  it("says what kind of venue and how often it is cited, when known", () => {
    const view = buildGraphView(response({
      nodes: [paper("a"), citer("doi:1", { status: "preprint", citations: 0 }), citer("doi:2")],
      links: [{ source: "doi:1", target: "a" }, { source: "doi:2", target: "a" }],
    }));
    const known = view.nodes.find((n) => n.id === "doi:1")!;
    expect(nodeDetail(known, label)).toBe("Not in your library · preprint · cites 1 paper of yours · cited 0 times");
    // Nothing is claimed about a paper that has not been looked up.
    const unknown = view.nodes.find((n) => n.id === "doi:2")!;
    expect(nodeDetail(unknown, label)).toBe("Not in your library · cites 1 paper of yours");
  });

  it("carries a feed row's status and count onto its dot", () => {
    const item = { doi: "10.1/X", title: "T", authors: "", pub_year: "2024", venue: "", seeds: [], overlap: 1 };
    const g = buildFeedGraph([
      { ...item, preprint: true, cited_by: 12 },
      { ...item, doi: "10.1/Y", peer_reviewed: true, cited_by: -1 },
      { ...item, doi: "10.1/Z" },
    ], "Robotics");
    expect(g.nodes.map((n) => [n.status, n.citations])).toEqual([
      ["preprint", 12], ["published", undefined], [undefined, undefined],
    ]);
  });
});

describe("mergeGraph", () => {
  const base = response({
    nodes: [paper("a"), paper("b"), citer("doi:1")],
    links: [{ source: "doi:1", target: "a" }],
  });

  it("adds only what is new", () => {
    const merged = mergeGraph(base, {
      nodes: [citer("doi:1"), citer("doi:2")],
      links: [{ source: "doi:1", target: "a" }, { source: "doi:2", target: "a" }, { source: "doi:2", target: "b" }],
    });
    expect(merged.nodes.map((n) => n.id)).toEqual(["a", "b", "doi:1", "doi:2"]);
    expect(merged.links).toHaveLength(3);
  });

  it("adds an edge between papers already on the map", () => {
    // Expanding a paper can reveal that a citer already drawn cites it too.
    const merged = mergeGraph(base, { nodes: [], links: [{ source: "doi:1", target: "b" }] });
    expect(merged.links).toContainEqual({ source: "doi:1", target: "b" });
  });

  it("drops an edge to a paper the map does not have", () => {
    const merged = mergeGraph(base, {
      nodes: [citer("doi:2")],
      links: [{ source: "doi:2", target: "a" }, { source: "doi:2", target: "not-on-this-map" }],
    });
    expect(merged.links).toHaveLength(2);
  });

  it("hands back the same map when there is nothing to add", () => {
    expect(mergeGraph(base, { nodes: [citer("doi:1")], links: [{ source: "doi:1", target: "a" }] })).toBe(base);
  });
});

describe("commonNeighbours", () => {
  const view = buildGraphView(response({
    nodes: [paper("a"), paper("b"), paper("c"), citer("both"), citer("only-a"), citer("ref")],
    links: [
      { source: "both", target: "a" }, { source: "both", target: "b" },
      { source: "only-a", target: "a" },
      { source: "a", target: "ref" }, { source: "b", target: "ref" },
      { source: "c", target: "a" }, { source: "c", target: "b" },
      { source: "a", target: "b" },
    ],
  }));
  const adj = buildAdjacency(view);

  it("finds the papers citing every one of the selection", () => {
    expect(commonNeighbours(adj, ["a", "b"]).citers.sort()).toEqual(["both", "c"]);
  });

  it("finds the papers every one of the selection cites", () => {
    expect(commonNeighbours(adj, ["a", "b"]).references).toEqual(["ref"]);
  });

  it("never names a selected paper as something the selection shares", () => {
    // a cites b, and c cites both; with c selected too, b is cited by a and c
    // but is itself part of the question.
    const shared = commonNeighbours(adj, ["a", "c"]);
    expect(shared.references).not.toContain("a");
    expect(shared.references).not.toContain("c");
    expect(shared.references).toEqual(["b"]);
  });

  it("has nothing to say about one paper", () => {
    expect(commonNeighbours(adj, ["a"])).toEqual({ citers: [], references: [] });
  });
});

describe("shortestPath", () => {
  // a ← x → b,  b → c,  d on its own; and a long way round a ← y ← z → c.
  const view = buildGraphView(response({
    nodes: [paper("a"), paper("b"), paper("c"), paper("d"), citer("x"), citer("y"), citer("z")],
    links: [
      { source: "x", target: "a" }, { source: "x", target: "b" }, { source: "b", target: "c" },
      { source: "y", target: "a" }, { source: "z", target: "y" }, { source: "z", target: "c" },
    ],
  }));
  const adj = buildAdjacency(view);

  it("finds the shortest chain, whichever way the citations point", () => {
    expect(shortestPath(adj, "a", "b")).toEqual(["a", "x", "b"]);
    expect(shortestPath(adj, "a", "c")).toEqual(["a", "x", "b", "c"]);
  });

  it("is one step for papers that cite each other", () => {
    expect(shortestPath(adj, "c", "b")).toEqual(["c", "b"]);
  });

  it("goes round a paper that is not being drawn", () => {
    expect(shortestPath(adj, "a", "c", new Set(["x"]))).toEqual(["a", "y", "z", "c"]);
  });

  it("says so when nothing joins them", () => {
    expect(shortestPath(adj, "a", "d")).toBeNull();
    expect(shortestPath(adj, "a", "missing")).toBeNull();
  });

  it("names the citations along a path either way round", () => {
    expect(pathLinkKeys(["a", "x", "b"])).toEqual(["a>x", "x>a", "x>b", "b>x"]);
  });
});

describe("bridgePairs", () => {
  it("splits the bridges by the two collections each one joins", () => {
    const view = buildGraphView(response({
      nodes: [
        paper("r", { collection: "Robotics" }), paper("v", { collection: "Vision" }), paper("n", { collection: "NLP" }),
        citer("rv1"), citer("rv2"), citer("all"), citer("r-only"),
      ],
      links: [
        { source: "rv1", target: "r" }, { source: "rv1", target: "v" },
        { source: "rv2", target: "r" }, { source: "rv2", target: "v" },
        { source: "all", target: "r" }, { source: "all", target: "v" }, { source: "all", target: "n" },
        { source: "r-only", target: "r" },
      ],
    }));
    const pairs = bridgePairs(view);
    // Busiest pair first; a paper citing three collections is in all three.
    expect(pairs[0]).toEqual({ a: "Robotics", b: "Vision", ids: ["rv1", "rv2", "all"] });
    expect(pairs.slice(1).map((p) => [p.a, p.b, p.ids])).toEqual([
      ["NLP", "Robotics", ["all"]],
      ["NLP", "Vision", ["all"]],
    ]);
  });
});

describe("the author lens", () => {
  it("treats the spellings of one name as one author", () => {
    expect(authorKey("Ashish Vaswani")).toBe("vaswani a");
    expect(authorKey("A. Vaswani")).toBe("vaswani a");
    expect(authorKey("Vaswani, A.")).toBe("vaswani a");
    expect(authorKey("Łukasz Kaiser")).toBe(authorKey("L. Kaiser"));
    expect(authorKey("José García")).toBe("garcia j");
  });

  it("keeps different people apart", () => {
    expect(authorKey("Noam Shazeer")).not.toBe(authorKey("Ashish Vaswani"));
    expect(authorKey("")).toBe("");
  });

  it("reads an author list whichever way it is punctuated", () => {
    expect(nodeAuthors({ authors: "A. Vaswani, N. Shazeer and J. Uszkoreit" })).toEqual(["A. Vaswani", "N. Shazeer", "J. Uszkoreit"]);
    expect(nodeAuthors({ authors: "Vaswani, A.; Shazeer, N." })).toEqual(["Vaswani, A.", "Shazeer, N."]);
    expect(nodeAuthors({})).toEqual([]);
  });

  it("finds an author's papers across the map, the reader's own first", () => {
    const view = buildGraphView(response({
      nodes: [
        citer("doi:1", { authors: "A. Vaswani, N. Shazeer", year: "2023" }),
        paper("a", { authors: "Ashish Vaswani", year: "2017" }),
        citer("doi:2", { authors: "N. Shazeer" }),
      ],
      links: [{ source: "doi:1", target: "a" }, { source: "doi:2", target: "a" }],
    }));
    expect(nodesByAuthor(view.nodes, "Vaswani, A.").map((n) => n.id)).toEqual(["a", "doi:1"]);
    expect(nodesByAuthor(view.nodes, "")).toEqual([]);
  });
});
