import { describe, it, expect } from "vitest";
import {
  initialTicks, nextTick, planCollectionUpdates, resultingFilings, unfiledTick,
} from "./collectionMembership";

const ORDER = ["Networking", "Security", "Thesis"];

describe("initialTicks", () => {
  it("ticks what one paper is in", () => {
    expect(Object.fromEntries(initialTicks([["Networking"]]))).toEqual({ Networking: "on" });
  });
  it("shows a collection only some of a selection is in as mixed (UI audit #65)", () => {
    const ticks = initialTicks([["Networking"], []]);
    expect(ticks.get("Networking")).toBe("mixed");
    expect(unfiledTick([["Networking"], []], ticks, ORDER)).toBe("mixed");
  });
  it("ticks a collection every selected paper is in", () => {
    expect(initialTicks([["Security", "Thesis"], ["Thesis"]]).get("Thesis")).toBe("on");
  });
});

describe("nextTick", () => {
  it("goes mixed → on → off → on", () => {
    expect(nextTick("mixed")).toBe("on");
    expect(nextTick("on")).toBe("off");
    expect(nextTick("off")).toBe("on");
    expect(nextTick(undefined)).toBe("on");
  });
});

describe("resultingFilings", () => {
  it("leaves a mixed collection as each paper had it", () => {
    const ticks = initialTicks([["Networking"], []]);
    expect(resultingFilings(["Networking"], ticks, ORDER)).toEqual(["Networking"]);
    expect(resultingFilings([], ticks, ORDER)).toEqual([]);
  });
  it("keeps the primary collection first and appends additions in list order", () => {
    const ticks = new Map([["Thesis", "on" as const], ["Security", "on" as const], ["Networking", "on" as const]]);
    expect(resultingFilings(["Thesis"], ticks, ORDER)).toEqual(["Thesis", "Networking", "Security"]);
  });
  it("adds a typed new collection", () => {
    expect(resultingFilings([], new Map(), ORDER, " New ")).toEqual(["New"]);
  });
});

describe("planCollectionUpdates", () => {
  it("writes nothing when nothing changed", () => {
    const memberships = [["Networking"], []];
    expect(planCollectionUpdates(["a", "b"], memberships, initialTicks(memberships), ORDER)).toEqual([]);
  });
  it("groups papers that end up in the same collections", () => {
    const memberships = [["Networking"], [], ["Security"]];
    const ticks = initialTicks(memberships);
    ticks.set("Thesis", "on");
    expect(planCollectionUpdates(["a", "b", "c"], memberships, ticks, ORDER)).toEqual([
      { ids: ["a"], paths: ["Networking", "Thesis"] },
      { ids: ["b"], paths: ["Thesis"] },
      { ids: ["c"], paths: ["Security", "Thesis"] },
    ]);
  });
  it("unfiles every paper when every tick is off", () => {
    const memberships = [["Networking"], ["Networking", "Security"]];
    const ticks = initialTicks(memberships);
    for (const k of ticks.keys()) ticks.set(k, "off");
    expect(unfiledTick(memberships, ticks, ORDER)).toBe("on");
    expect(planCollectionUpdates(["a", "b"], memberships, ticks, ORDER)).toEqual([{ ids: ["a", "b"], paths: [] }]);
  });
});
