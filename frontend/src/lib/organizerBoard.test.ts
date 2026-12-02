import { describe, it, expect } from "vitest";
import {
  addGroup, buildBoard, groupPath, moveDocuments, movesFor, nameErrors, normalizePath,
  removeGroup, renameGroup, replayBoard, tallyBoard, unusedName, type Board,
} from "./organizerBoard";
import type { OrganizationPlan, OrganizationPlanDocument } from "../types/libraryAssistant";

const doc = (id: string): OrganizationPlanDocument => ({ id, title: `Paper ${id}`, from_collection: "" });

function plan(overrides: Partial<OrganizationPlan> = {}): OrganizationPlan {
  return {
    id: "plan-1",
    summary: "",
    groups: [
      { collection: "Security", rationale: "fits", existing: true, documents: [doc("a"), doc("b")] },
      { collection: "Quantum Sensing", rationale: "new topic", documents: [doc("c"), doc("d")] },
    ],
    unplaced: [doc("e")],
    planned_document_ids: ["a", "b", "c", "d"],
    ...overrides,
  };
}

const ids = (board: Board) => ({
  groups: board.groups.map((group) => group.documents.map((document) => document.id)),
  unplaced: board.unplaced.map((document) => document.id),
});

describe("buildBoard", () => {
  it("keeps the papers the plan left alone on the board", () => {
    expect(ids(buildBoard(plan(), ""))).toEqual({ groups: [["a", "b"], ["c", "d"]], unplaced: ["e"] });
  });

  it("names a sub-collection by its leaf and files it under the parent", () => {
    const board = buildBoard(plan({
      parent_collection: "Thesis",
      groups: [{ collection: "Thesis/Private Set Intersection", rationale: "", documents: [doc("a")] }],
    }), "Thesis");
    expect(board.groups[0].name).toBe("Private Set Intersection");
    expect(groupPath(board.groups[0], "Thesis")).toBe("Thesis/Private Set Intersection");
  });
});

describe("moveDocuments", () => {
  it("moves between destinations and back to staying put", () => {
    const board = buildBoard(plan(), "");
    const [security, quantum] = board.groups;
    const moved = moveDocuments(board, ["a", "e"], quantum.id);
    expect(ids(moved)).toEqual({ groups: [["b"], ["c", "d", "a", "e"]], unplaced: [] });
    expect(ids(moveDocuments(moved, ["c"], null))).toEqual({ groups: [["b"], ["d", "a", "e"]], unplaced: ["c"] });
    expect(ids(moveDocuments(moved, ["zzz"], security.id))).toEqual(ids(moved));
  });

  it("does nothing for a destination that is gone", () => {
    const board = buildBoard(plan(), "");
    expect(moveDocuments(board, ["a"], "missing")).toBe(board);
  });
});

describe("removeGroup", () => {
  it("returns a removed destination's papers to staying put", () => {
    const board = buildBoard(plan(), "");
    expect(ids(removeGroup(board, board.groups[1].id))).toEqual({ groups: [["a", "b"]], unplaced: ["e", "c", "d"] });
  });
});

describe("addGroup", () => {
  it("reuses a destination already on the board, whatever its case", () => {
    const board = buildBoard(plan(), "");
    const added = addGroup(board, "security", "");
    expect(added.board).toBe(board);
    expect(added.groupID).toBe(board.groups[0].id);
  });

  it("adds an empty destination and says which one it is", () => {
    const board = buildBoard(plan(), "");
    const added = addGroup(board, "Robotics", "");
    expect(added.board.groups).toHaveLength(3);
    expect(added.board.groups[2]).toMatchObject({ id: added.groupID, name: "Robotics", documents: [] });
  });

  it("offers a name nothing on the board uses", () => {
    let board = buildBoard(plan(), "");
    board = addGroup(board, "New collection", "").board;
    expect(unusedName(board, "New collection")).toBe("New collection 2");
  });
});

describe("nameErrors", () => {
  it("blocks an unnamed destination only when it would file something", () => {
    let board = buildBoard(plan(), "");
    board = renameGroup(board, board.groups[1].id, "  ");
    expect(nameErrors(board, false).get(board.groups[1].id)).toMatch(/name/);
    const emptied = moveDocuments(board, ["c", "d"], null);
    expect(nameErrors(emptied, false).size).toBe(0);
  });

  it("flags both destinations when two share a name", () => {
    let board = buildBoard(plan(), "");
    board = renameGroup(board, board.groups[1].id, "SECURITY");
    expect([...nameErrors(board, false).keys()]).toEqual([board.groups[0].id, board.groups[1].id]);
  });

  it("refuses nesting when one collection is being subdivided", () => {
    let board = buildBoard(plan(), "Thesis");
    board = renameGroup(board, board.groups[0].id, "A/B");
    expect(nameErrors(board, true).has(board.groups[0].id)).toBe(true);
    expect(nameErrors(board, false).has(board.groups[0].id)).toBe(false);
  });
});

describe("movesFor", () => {
  it("files every grouped paper and none that stay put", () => {
    let board = buildBoard(plan(), "");
    board = renameGroup(board, board.groups[1].id, " Physics / Quantum ");
    expect(movesFor(board, "")).toEqual([
      { document_id: "a", collection: "Security" },
      { document_id: "b", collection: "Security" },
      { document_id: "c", collection: "Physics/Quantum" },
      { document_id: "d", collection: "Physics/Quantum" },
    ]);
    expect(normalizePath(" a // b ")).toBe("a/b");
  });
});

describe("replayBoard", () => {
  it("keeps the reader's grouping and drops papers the new plan no longer covers", () => {
    let board = buildBoard(plan(), "");
    board = moveDocuments(board, ["e"], board.groups[0].id);
    const replayed = replayBoard(plan({ id: "plan-2", scope_document_ids: ["a", "c", "d", "e"] }), board);
    expect(ids(replayed.board)).toEqual({ groups: [["a", "e"], ["c", "d"]], unplaced: [] });
    expect(replayed.dropped.map((document) => document.id)).toEqual(["b"]);
  });
});

describe("tallyBoard", () => {
  it("counts existing and new destinations apart, ignoring empty ones", () => {
    let board = buildBoard(plan(), "");
    board = addGroup(board, "Empty", "").board;
    const tally = tallyBoard(board, (group) => group.name === "Security");
    expect(tally).toEqual({ existingPapers: 2, existingGroups: 1, newPapers: 2, newGroups: 1, staying: 1 });
  });
});
