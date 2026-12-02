import { describe, expect, it } from "vitest";
import { ACTIONS_TRACK, DEFAULT_COLUMNS, LIBRARY_COLUMNS, fitColumns, type ColumnId } from "./libraryColumns";

const ALL: ColumnId[] = ["authors", "venue", "year", "cites", "tags", "collection", "added"];

describe("fitColumns", () => {
  it("keeps everything chosen on a wide list", () => {
    const fit = fitColumns(ALL, 1600, false);
    expect(fit.visible).toEqual(ALL);
    expect(fit.hidden).toEqual([]);
  });

  it("assumes a wide list before the first measurement", () => {
    expect(fitColumns(ALL, 0, false).hidden).toEqual([]);
  });

  it("drops the least load-bearing columns first as the list narrows", () => {
    const fit = fitColumns(ALL, 700, false);
    expect(fit.visible).toContain("authors");
    expect(fit.visible).toContain("year");
    expect(fit.hidden).toContain("tags");
  });

  it("keeps the table's column order regardless of the drop order", () => {
    const fit = fitColumns(ALL, 800, false);
    const order = ALL.filter((id) => fit.visible.includes(id));
    expect(fit.visible).toEqual(order);
  });

  it("fills freed room with narrower columns rather than truncating", () => {
    // Not enough for the venue, but the year and cited-by count still fit.
    const fit = fitColumns(["authors", "venue", "year", "cites"], 620, false);
    expect(fit.visible).toContain("year");
    expect(fit.visible).toContain("cites");
    expect(fit.hidden).toEqual(["venue"]);
  });

  it("never renders a column the reader turned off", () => {
    // The track comes from the spec rather than being restated here: what this
    // asserts is that exactly one optional column lands between the title and
    // the actions slot, not how wide that column happens to be this week.
    const yearTrack = LIBRARY_COLUMNS.find((c) => c.id === "year")!.track;
    const fit = fitColumns(["year"], 1600, false);
    expect(fit.visible).toEqual(["year"]);
    expect(fit.gridTemplate).toBe(`minmax(0, 4fr) ${yearTrack} ${ACTIONS_TRACK}`);
  });

  it("makes room for the selection checkbox column", () => {
    const wide = fitColumns(DEFAULT_COLUMNS, 1600, true);
    expect(wide.gridTemplate.startsWith("1.6rem ")).toBe(true);
  });

  it("still shows the title when nothing else fits", () => {
    const fit = fitColumns(ALL, 200, false);
    expect(fit.visible).toEqual([]);
    expect(fit.gridTemplate).toBe(`minmax(0, 4fr) ${ACTIONS_TRACK}`);
  });
});
