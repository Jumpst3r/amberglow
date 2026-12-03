import { describe, expect, it } from "vitest";
import {
  activeFilterCount,
  decodeMapState,
  encodeMapState,
  filterBounds,
  isHiddenKind,
  isNarrowing,
  noMapFilters,
  passesFilters,
  restingMapState,
  sameMapState,
  type MapFilters,
  type MapState,
} from "./mapFilters";
import { buildGraphView, type GraphNode, type PaperGraphNode } from "./paperGraph";

/** A small map: two of the reader's papers, three citers and a reference. */
function nodes(): Record<string, GraphNode> {
  const raw: PaperGraphNode[] = [
    { id: "a", title: "A", in_library: true, collection: "Robotics", cited_by: 3, year: "2015" },
    { id: "b", title: "B", in_library: true, collection: "Vision", cited_by: 1, year: "2021" },
    { id: "journal", title: "J", in_library: false, collection: "", cited_by: 0, year: "2022", status: "published", citations: 250, reach: 2 },
    { id: "arxiv", title: "P", in_library: false, collection: "", cited_by: 0, year: "2024", status: "preprint", citations: 3, reach: 1 },
    { id: "unknown", title: "U", in_library: false, collection: "", cited_by: 0, reach: 1 },
    { id: "ref", title: "R", in_library: false, collection: "", cited_by: 2, year: "1998" },
  ];
  const view = buildGraphView({
    nodes: raw,
    links: [
      { source: "journal", target: "a" }, { source: "journal", target: "b" },
      { source: "arxiv", target: "a" }, { source: "unknown", target: "a" },
      { source: "a", target: "ref" }, { source: "b", target: "ref" },
    ],
    citer_cap: 12,
  });
  return Object.fromEntries(view.nodes.map((n) => [n.id, n]));
}

const lit = (f: Partial<MapFilters>) => {
  const all = nodes();
  const filters = { ...noMapFilters, ...f };
  return Object.keys(all).filter((id) => passesFilters(all[id], filters)).sort();
};

describe("passesFilters", () => {
  it("lights everything at rest", () => {
    expect(lit({})).toHaveLength(6);
    expect(isNarrowing(noMapFilters)).toBe(false);
  });

  it("keeps the reader's own papers lit through a question about the cloud", () => {
    expect(lit({ status: ["preprint"] })).toEqual(["a", "arxiv", "b"]);
    expect(lit({ minReach: 2 })).toEqual(["a", "b", "journal", "ref"]);
    expect(lit({ minCitations: 100 })).toEqual(["a", "b", "journal"]);
  });

  it("treats a paper nobody has looked up as its own status, not as either", () => {
    expect(lit({ status: ["published"] })).not.toContain("unknown");
    expect(lit({ status: ["preprint"] })).not.toContain("unknown");
    // The reference was never looked up either.
    expect(lit({ status: ["unknown"] })).toEqual(["a", "b", "ref", "unknown"]);
    expect(lit({ status: ["published", "preprint"] })).toEqual(["a", "arxiv", "b", "journal"]);
  });

  it("does not let an unknown citation count through a citation floor", () => {
    expect(lit({ minCitations: 1 })).not.toContain("unknown");
    expect(lit({ minCitations: 1 })).toContain("arxiv");
  });

  it("applies a year range to the reader's own papers as well", () => {
    expect(lit({ yearFrom: 2020 })).toEqual(["arxiv", "b", "journal"]);
    expect(lit({ yearTo: 2015 })).toEqual(["a", "ref"]);
    expect(lit({ yearFrom: 2021, yearTo: 2022 })).toEqual(["b", "journal"]);
  });

  it("greys an undated paper once a year is asked for", () => {
    expect(lit({ yearFrom: 1900 })).not.toContain("unknown");
  });

  it("counts a reference's ties by the papers of the reader's that cite it", () => {
    expect(lit({ minReach: 2 })).toContain("ref");
    expect(lit({ minReach: 3 })).not.toContain("ref");
  });
});

describe("the kind switches", () => {
  it("take a kind of outside paper off the canvas without narrowing", () => {
    const all = nodes();
    const f = { ...noMapFilters, hideFoundations: true };
    expect(isHiddenKind(all.ref, f)).toBe(true);
    expect(isHiddenKind(all.journal, f)).toBe(false);
    expect(isHiddenKind(all.a, { ...noMapFilters, hideCiters: true, hideFoundations: true })).toBe(false);
    expect(isNarrowing(f)).toBe(false);
    expect(activeFilterCount(f)).toBe(1);
  });
});

describe("filterBounds", () => {
  it("reads what the controls need off the map", () => {
    const b = filterBounds(Object.values(nodes()));
    expect(b.years).toEqual([1998, 2024]);
    expect(b.maxReach).toBe(2);
    expect(b.status).toEqual({ published: 1, preprint: 1, unknown: 2 });
    expect(b.hasCitations).toBe(true);
    expect([b.citers, b.foundations]).toEqual([3, 1]);
  });

  it("does not let one old classic own the year slider", () => {
    const all = Object.values(nodes());
    all[5] = { ...all[5], year: "1950" };
    expect(filterBounds(all).years).toEqual([1984, 2024]);
  });

  it("offers no year slider to a map with no years", () => {
    expect(filterBounds([]).years).toBeNull();
  });
});

describe("the map as a link", () => {
  const state: MapState = {
    layout: "timeline",
    sizeBy: "citations",
    filters: {
      status: ["preprint", "unknown"],
      yearFrom: 2019,
      yearTo: null,
      minReach: 3,
      minCitations: 50,
      hideCiters: false,
      hideFoundations: true,
    },
    group: ["aaaaaaaa-0000-0000-0000-000000000001", "doi:10.1/a,b&c=d"],
  };

  const roundTrip = (s: MapState) => {
    const params = new URLSearchParams();
    for (const [k, v] of encodeMapState(s)) params.append(k, v);
    // Through a real query string, the way a pasted link arrives.
    return decodeMapState(new URLSearchParams(params.toString()));
  };

  it("survives a trip through a query string", () => {
    expect(roundTrip(state)).toEqual(state);
  });

  it("writes nothing for a map nobody has touched", () => {
    expect(encodeMapState(restingMapState)).toEqual([]);
    expect(decodeMapState(new URLSearchParams(""))).toEqual(restingMapState);
  });

  it("keeps an open-ended year range open", () => {
    expect(roundTrip({ ...restingMapState, filters: { ...noMapFilters, yearTo: 2020 } }).filters)
      .toMatchObject({ yearFrom: null, yearTo: 2020 });
  });

  it("drops what it does not recognise rather than trusting it", () => {
    const decoded = decodeMapState(new URLSearchParams(
      "layout=spiral&size=huge&status=preprint,retracted&years=soon&reach=-4&cited=lots&hide=everything&collection=Robotics"
    ));
    expect(decoded).toEqual({ ...restingMapState, filters: { ...noMapFilters, status: ["preprint"] } });
  });

  it("can tell whether two states are the same link", () => {
    expect(sameMapState(state, roundTrip(state))).toBe(true);
    expect(sameMapState(state, restingMapState)).toBe(false);
  });
});
