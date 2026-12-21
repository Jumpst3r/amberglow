import { describe, expect, it } from "vitest";
import { mergePickSlots, type PickSlot } from "./usePickSlots";
import type { LibraryPick } from "../lib/libraryPicks";

const pick = (doi: string) => ({ doi, title: doi, collection: "" }) as unknown as LibraryPick;
const stay = (doi: string): PickSlot => ({ pick: pick(doi), motion: "stay" });
const shape = (slots: PickSlot[]) => slots.map((s) => `${s.pick.doi}:${s.motion}`).join(" ");

describe("mergePickSlots", () => {
  it("puts a new pick where the one it replaces leaves", () => {
    expect(shape(mergePickSlots([stay("a"), stay("b"), stay("c")], [pick("a"), pick("d"), pick("c")])))
      .toBe("a:stay b:leave d:enter c:stay");
  });

  it("keeps the new order and adds at the end", () => {
    expect(shape(mergePickSlots([stay("a"), stay("b")], [pick("b"), pick("a"), pick("e")])))
      .toBe("b:stay a:stay e:enter");
  });

  it("lets every row go when the strip empties, and drops rows already gone", () => {
    expect(shape(mergePickSlots([stay("a"), { pick: pick("x"), motion: "leave" }], [])))
      .toBe("a:leave");
  });
});
