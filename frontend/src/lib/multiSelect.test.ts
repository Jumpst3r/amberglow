import { describe, it, expect } from "vitest";
import { applyMultiSelect } from "./multiSelect";

const ORDER = ["a", "b", "c", "d", "e"];
const ALL_SELECTABLE = new Set(ORDER);

function run(
  overrides: Partial<Parameters<typeof applyMultiSelect>[0]> & { targetId: string },
) {
  return applyMultiSelect({
    orderedIds: ORDER,
    selectableIds: ALL_SELECTABLE,
    selected: new Set<string>(),
    anchorId: null,
    mods: { shiftKey: false, toggleKey: false },
    ...overrides,
  });
}

describe("applyMultiSelect", () => {
  it("selects a row on a plain click and makes it the anchor", () => {
    const res = run({ targetId: "b" });
    expect([...res.selected]).toEqual(["b"]);
    expect(res.anchorId).toBe("b");
  });

  it("deselects an already-selected row", () => {
    const res = run({ targetId: "b", selected: new Set(["b", "c"]) });
    expect([...res.selected].sort()).toEqual(["c"]);
    expect(res.anchorId).toBe("b");
  });

  it("ctrl-click adds to the existing selection", () => {
    const res = run({
      targetId: "d",
      selected: new Set(["b"]),
      anchorId: "b",
      mods: { shiftKey: false, toggleKey: true },
    });
    expect([...res.selected].sort()).toEqual(["b", "d"]);
    expect(res.anchorId).toBe("d");
  });

  it("shift-click selects the inclusive range from the anchor downwards", () => {
    const res = run({
      targetId: "d",
      selected: new Set(["b"]),
      anchorId: "b",
      mods: { shiftKey: true, toggleKey: false },
    });
    expect([...res.selected].sort()).toEqual(["b", "c", "d"]);
  });

  it("shift-click works upwards too", () => {
    const res = run({
      targetId: "a",
      selected: new Set(["d"]),
      anchorId: "d",
      mods: { shiftKey: true, toggleKey: false },
    });
    expect([...res.selected].sort()).toEqual(["a", "b", "c", "d"]);
  });

  it("keeps the anchor so a second shift-click re-extends from the same row", () => {
    const first = run({
      targetId: "c",
      anchorId: "b",
      selected: new Set(["b"]),
      mods: { shiftKey: true, toggleKey: false },
    });
    expect(first.anchorId).toBe("b");
    const second = applyMultiSelect({
      orderedIds: ORDER,
      selectableIds: ALL_SELECTABLE,
      selected: first.selected,
      anchorId: first.anchorId,
      targetId: "e",
      mods: { shiftKey: true, toggleKey: false },
    });
    expect([...second.selected].sort()).toEqual(["b", "c", "d", "e"]);
  });

  it("skips rows that are not selectable when extending a range", () => {
    const res = run({
      targetId: "d",
      anchorId: "a",
      selectableIds: new Set(["a", "b", "d", "e"]), // "c" is a shared doc
      mods: { shiftKey: true, toggleKey: false },
    });
    expect([...res.selected].sort()).toEqual(["a", "b", "d"]);
  });

  it("ignores clicks on rows that are not selectable", () => {
    const res = run({
      targetId: "c",
      selected: new Set(["a"]),
      anchorId: "a",
      selectableIds: new Set(["a", "b"]),
      mods: { shiftKey: false, toggleKey: true },
    });
    expect([...res.selected]).toEqual(["a"]);
    expect(res.anchorId).toBe("a");
  });

  it("falls back to a toggle when the anchor is off the current page", () => {
    const res = run({
      targetId: "c",
      anchorId: "z",
      selected: new Set(["a"]),
      mods: { shiftKey: true, toggleKey: false },
    });
    expect([...res.selected].sort()).toEqual(["a", "c"]);
    expect(res.anchorId).toBe("c");
  });

  it("falls back to a toggle when shift-clicking with no anchor yet", () => {
    const res = run({ targetId: "c", mods: { shiftKey: true, toggleKey: false } });
    expect([...res.selected]).toEqual(["c"]);
    expect(res.anchorId).toBe("c");
  });

  it("shift-clicking the anchor itself toggles it off", () => {
    const res = run({
      targetId: "b",
      anchorId: "b",
      selected: new Set(["b"]),
      mods: { shiftKey: true, toggleKey: false },
    });
    expect([...res.selected]).toEqual([]);
  });

  it("does not mutate the selection it was given", () => {
    const selected = new Set(["a"]);
    run({ targetId: "b", selected });
    expect([...selected]).toEqual(["a"]);
  });
});
