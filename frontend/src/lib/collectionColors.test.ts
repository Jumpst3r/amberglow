import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { getCollectionColor } from "./collectionColors";

describe("getCollectionColor", () => {
  beforeEach(() => {
    vi.stubGlobal("document", { documentElement: { classList: { contains: () => false } } });
  });
  afterEach(() => vi.unstubAllGlobals());

  it("depends on the collection's path alone", () => {
    expect(getCollectionColor("Thesis")).toEqual(getCollectionColor("Thesis"));
  });

  it("uses the whole palette", () => {
    const seen = new Set(Array.from({ length: 200 }, (_, i) => getCollectionColor(`Collection ${i}`).solid));
    expect(seen.size).toBe(8);
  });
});
