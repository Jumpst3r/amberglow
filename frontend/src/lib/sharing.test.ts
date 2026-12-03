import { describe, expect, it } from "vitest";
import {
  findSharedCollection, flattenSharedCollections, sharedCollectionPath, sharedCollectionSubtreeIDs,
  type SharedCollection,
} from "./sharing";

const shared = (id: string, name: string, children: SharedCollection[] = []): SharedCollection => ({
  id,
  name,
  owner_id: "owner@example.com",
  owner_name: "Owner",
  owner_avatar: "",
  permission: "read",
  document_count: 1,
  children,
});

describe("shared collection trees", () => {
  const roots = [shared("root", "Thesis", [
    shared("related", "Related Work", [shared("seminal", "Seminal")]),
    shared("drafts", "Drafts"),
  ])];

  it("flattens a shared subtree in parent-first reading order", () => {
    expect(flattenSharedCollections(roots).map(({ shared: node, depth }) => [node.id, depth])).toEqual([
      ["root", 0], ["related", 1], ["seminal", 2], ["drafts", 1],
    ]);
  });

  it("finds descendants and scopes a child to its own subtree", () => {
    expect(findSharedCollection(roots, "seminal")?.name).toBe("Seminal");
    expect(sharedCollectionPath(roots, "seminal")).toBe("Thesis/Related Work/Seminal");
    expect([...sharedCollectionSubtreeIDs(roots, "related")]).toEqual(["related", "seminal"]);
  });
});
