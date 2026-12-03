import { describe, it, expect } from "vitest";
import {
  collectionMatches,
  filterCollectionNodes,
  compareCollectionPaths,
  buildCollectionTree,
  visibleCollectionNodes,
  validMoveTargets,
  isInCollection,
  ancestorPaths,
  parentCollectionPath,
  collectionLabel,
} from "./collectionTree";

const docs = [
  { collection: "Thesis" },
  { collection: "Thesis/Related Work" },
  { collection: "Thesis/Related Work/Seminal" },
  { collection: "Teaching" },
  { collection: "" },
];

describe("collection paths", () => {
  it("splits a path into its own name and its parent", () => {
    expect(collectionLabel("Thesis/Related Work")).toBe("Related Work");
    expect(collectionLabel("Thesis")).toBe("Thesis");
    expect(parentCollectionPath("Thesis/Related Work")).toBe("Thesis");
    expect(parentCollectionPath("Thesis")).toBe("");
    expect(ancestorPaths("Thesis/Related Work/Seminal")).toEqual(["Thesis", "Thesis/Related Work"]);
  });

  it("counts a document as inside a collection's whole subtree", () => {
    expect(isInCollection("Thesis/Related Work", "Thesis")).toBe(true);
    expect(isInCollection("Thesis", "Thesis")).toBe(true);
    // A sibling whose name merely starts with the same letters is not inside it.
    expect(isInCollection("Thesis Notes", "Thesis")).toBe(false);
    expect(isInCollection("", "Thesis")).toBe(false);
  });
});

describe("buildCollectionTree", () => {
  it("counts a paper in every collection it belongs to without double-counting a subtree", () => {
    const tree = buildCollectionTree(
      ["Research", "Research/Methods", "Teaching"],
      [{ collection: "Research", collections: ["Research", "Research/Methods", "Teaching"] }],
    );
    expect(tree.find((node) => node.path === "Research")?.count).toBe(1);
    expect(tree.find((node) => node.path === "Research/Methods")?.count).toBe(1);
    expect(tree.find((node) => node.path === "Teaching")?.count).toBe(1);
  });

  it("uses persisted sibling order while keeping each subtree together", () => {
    const tree = buildCollectionTree(
      ["Later", "First", "Later/Child", "First/Child"],
      [],
      [
        { id: "later", name: "Later", sort_order: 1 },
        { id: "first", name: "First", sort_order: 0 },
        { id: "later-child", name: "Later/Child", sort_order: 0 },
        { id: "first-child", name: "First/Child", sort_order: 0 },
      ],
    );
    expect(tree.map((node) => node.path)).toEqual([
      "First", "First/Child", "Later", "Later/Child",
    ]);
  });

  it("orders parents immediately before their children and counts subtrees", () => {
    const tree = buildCollectionTree(
      ["Thesis", "Thesis/Related Work", "Thesis/Related Work/Seminal", "Teaching"],
      docs,
    );
    expect(tree.map((n) => n.path)).toEqual([
      "Teaching",
      "Thesis",
      "Thesis/Related Work",
      "Thesis/Related Work/Seminal",
    ]);
    const thesis = tree.find((n) => n.path === "Thesis")!;
    expect(thesis.count).toBe(3);
    expect(thesis.ownCount).toBe(1);
    expect(thesis.depth).toBe(0);
    expect(thesis.hasChildren).toBe(true);

    const seminal = tree.find((n) => n.path === "Thesis/Related Work/Seminal")!;
    expect(seminal.count).toBe(1);
    expect(seminal.depth).toBe(2);
    expect(seminal.hasChildren).toBe(false);
  });

  // A library that only knows the deep path must still draw the levels above
  // it, or the tree has a hole where a parent should be.
  it("fills in intermediate levels that were not listed", () => {
    const tree = buildCollectionTree(["Thesis/Related Work/Seminal"], docs);
    expect(tree.map((n) => n.path)).toEqual([
      "Thesis",
      "Thesis/Related Work",
      "Thesis/Related Work/Seminal",
    ]);
  });

  // "/" sorts between a space and a letter, so a plain string sort puts
  // "Thesis Notes" between "Thesis" and its own children and the indented row
  // ends up under the wrong parent.
  it("keeps children under their parent even next to a similarly named sibling", () => {
    const tree = buildCollectionTree(
      ["Thesis", "Thesis/Ablations", "Thesis Notes", "Thesis-old", "Thesis/Related Work"],
      [],
    );
    expect(tree.map((n) => n.path)).toEqual([
      "Thesis",
      "Thesis/Ablations",
      "Thesis/Related Work",
      "Thesis Notes",
      "Thesis-old",
    ]);
  });

  it("orders a path before the paths nested inside it", () => {
    expect(compareCollectionPaths("Thesis", "Thesis/Ablations")).toBeLessThan(0);
    expect(compareCollectionPaths("Thesis Notes", "Thesis/Ablations")).toBeGreaterThan(0);
    expect(compareCollectionPaths("Thesis", "Thesis")).toBe(0);
  });

  it("leaves a flat library flat", () => {
    const tree = buildCollectionTree(["Notes", "Papers"], [{ collection: "Notes" }]);
    expect(tree.map((n) => [n.path, n.depth, n.hasChildren])).toEqual([
      ["Notes", 0, false],
      ["Papers", 0, false],
    ]);
  });
});

describe("visibleCollectionNodes", () => {
  it("hides what is folded up, but never the fold itself", () => {
    const tree = buildCollectionTree(
      ["Thesis", "Thesis/Related Work", "Thesis/Related Work/Seminal", "Teaching"],
      docs,
    );
    const visible = visibleCollectionNodes(tree, ["Thesis"]);
    expect(visible.map((n) => n.path)).toEqual(["Teaching", "Thesis"]);
  });

  it("shows everything when nothing is folded", () => {
    const tree = buildCollectionTree(["Thesis", "Thesis/Related Work"], docs);
    expect(visibleCollectionNodes(tree, []).length).toBe(tree.length);
  });
});

describe("validMoveTargets", () => {
  it("refuses a collection's own subtree, which would be a cycle", () => {
    const tree = buildCollectionTree(
      ["Thesis", "Thesis/Related Work", "Thesis/Related Work/Seminal", "Teaching"],
      docs,
    );
    expect(validMoveTargets(tree, "Thesis").map((n) => n.path)).toEqual(["Teaching"]);
  });
});

describe("filterCollectionNodes", () => {
  const tree = buildCollectionTree(
    ["Thesis", "Thesis/Related Work", "Thesis/Related Work/Seminal", "Teaching"],
    docs,
  );

  it("keeps every collection when nothing has been typed", () => {
    expect(filterCollectionNodes(tree, "").length).toBe(tree.length);
    expect(filterCollectionNodes(tree, "   ").length).toBe(tree.length);
  });

  it("holds a match's ancestors up so the tree still draws its nesting", () => {
    expect(filterCollectionNodes(tree, "seminal").map((n) => n.path)).toEqual([
      "Thesis", "Thesis/Related Work", "Thesis/Related Work/Seminal",
    ]);
  });

  it("matches the collection's own name, not the path it hangs off", () => {
    // "Thesis" is an ancestor of two of these, but only the collection whose
    // own name says "work" is an answer to the query.
    expect(filterCollectionNodes(tree, "work").map((n) => n.path)).toEqual([
      "Thesis", "Thesis/Related Work",
    ]);
    expect(filterCollectionNodes(tree, "thesis/").map((n) => n.path)).toEqual([]);
  });

  it("tells a match apart from an ancestor kept for context", () => {
    const kept = filterCollectionNodes(tree, "seminal");
    expect(kept.map((n) => collectionMatches(n, "seminal"))).toEqual([false, false, true]);
    // With no query every node counts as its own match.
    expect(kept.every((n) => collectionMatches(n, ""))).toBe(true);
  });

  it("finds nothing when nothing matches", () => {
    expect(filterCollectionNodes(tree, "zzz")).toEqual([]);
  });
});
