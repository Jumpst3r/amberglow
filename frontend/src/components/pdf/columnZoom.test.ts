import { describe, it, expect } from "vitest";
import { boundsOfItems, columnFitZoom, detectColumnBounds, spanBox, spanBoxes } from "./columnZoom";
import type { TextItem } from "./types";

const PAGE_W = 612;
const PAGE_H = 792;

function item(str: string, x: number, baseline: number, width: number, height = 9): TextItem {
  return { str, width, height, transform: [height, 0, 0, height, x, baseline] };
}

/** A two-column page: columns at 54..311 and 333..590, gutter 22pt wide. */
function twoColumnPage(lines = 50, rightLines = lines): TextItem[] {
  const items: TextItem[] = [];
  for (let line = 0; line < lines; line++) {
    items.push(item(`left line ${line}`, 54, 640 - line * 10.5, 257));
  }
  for (let line = 0; line < rightLines; line++) {
    items.push(item(`right line ${line}`, 333, 640 - line * 10.5, 257));
  }
  // A title spanning both columns, as every paper has.
  items.push(item("Attention Layouts for Narrow Viewports", 54, 720, 536, 17));
  return items;
}

/** Runs set across the measure: a title's lines, authors, a `figure*` caption. */
function spanningRuns(count: number): TextItem[] {
  return Array.from({ length: count }, (_, i) => item(`spanning ${i}`, 54, 730 - i * 14, 536, 11));
}

/** A single-column page with the same margins. */
function oneColumnPage(): TextItem[] {
  return Array.from({ length: 50 }, (_, line) => item(`line ${line}`, 54, 640 - line * 12, 504, 10));
}

describe("spanBox", () => {
  it("places a run from the top of the page", () => {
    expect(spanBox(item("body", 54, 700, 100), PAGE_H)).toEqual({ x0: 54, x1: 154, top: 792 - 700 - 9, height: 9 });
  });

  it("rejects runs with no usable geometry", () => {
    expect(spanBox({ str: "  ", width: 100, height: 9, transform: [9, 0, 0, 9, 54, 700] }, PAGE_H)).toBeNull();
    expect(spanBox({ str: "body", width: 0, height: 9, transform: [9, 0, 0, 9, 54, 700] }, PAGE_H)).toBeNull();
    expect(spanBox({ str: "body", width: 100, height: 9 }, PAGE_H)).toBeNull();
  });

  it("falls back to the text matrix when pdf.js reports no height", () => {
    expect(spanBox({ str: "body", width: 100, transform: [11, 0, 0, 11, 54, 700] }, PAGE_H)?.height).toBe(11);
  });
});

describe("boundsOfItems", () => {
  it("unions the boxes of the matched items", () => {
    const boxes = spanBoxes([item("a", 54, 700, 100), item("b", 54, 690, 120), item("c", 333, 500, 90)], PAGE_H);
    expect(boundsOfItems(boxes, [0, 1])).toEqual({ x0: 54, x1: 174, top: 792 - 700 - 9, bottom: 792 - 690 });
  });

  it("is null when no matched item has geometry", () => {
    expect(boundsOfItems(spanBoxes([item("a", 54, 700, 100)], PAGE_H), [7])).toBeNull();
  });
});

describe("detectColumnBounds", () => {
  it("finds the left column of a two-column page", () => {
    const boxes = spanBoxes(twoColumnPage(), PAGE_H);
    expect(detectColumnBounds(boxes, PAGE_W, 150)).toEqual({ left: 54, right: 311 });
  });

  it("finds the right column of a two-column page", () => {
    const boxes = spanBoxes(twoColumnPage(), PAGE_H);
    expect(detectColumnBounds(boxes, PAGE_W, 420)).toEqual({ left: 333, right: 590 });
  });

  it("is not fooled by a title crossing the gutter", () => {
    const withoutTitle = detectColumnBounds(spanBoxes(twoColumnPage().slice(0, -1), PAGE_H), PAGE_W, 150);
    expect(detectColumnBounds(spanBoxes(twoColumnPage(), PAGE_H), PAGE_W, 150)).toEqual(withoutTitle);
  });

  it("returns the full measure on a single-column page", () => {
    const bounds = detectColumnBounds(spanBoxes(oneColumnPage(), PAGE_H), PAGE_W, 300);
    expect(bounds).toEqual({ left: 54, right: 558 });
  });

  it("gives up on a page with almost no text", () => {
    const sparse = spanBoxes([item("fig. 1", 54, 700, 40)], PAGE_H);
    expect(detectColumnBounds(sparse, PAGE_W, 60)).toBeNull();
  });

  it("is not fooled by a page's worth of furniture crossing the gutter", () => {
    // Title, authors, affiliations, a full-width caption: enough runs across the
    // gutter that counting them all made it look as busy as a column, which
    // joined the two into one page-wide "column" and left a double-tap inert.
    const page = [...twoColumnPage(), ...spanningRuns(12)];
    expect(detectColumnBounds(spanBoxes(page, PAGE_H), PAGE_W, 150)).toEqual({ left: 54, right: 311 });
    expect(detectColumnBounds(spanBoxes(page, PAGE_H), PAGE_W, 420)).toEqual({ left: 333, right: 590 });
  });

  it("finds the columns of a sparse page carrying a full-width figure", () => {
    // Half the page is a figure, so each column holds a dozen lines — few enough
    // that a handful of caption runs used to outweigh them.
    const page = [...twoColumnPage(12), ...spanningRuns(4)];
    expect(detectColumnBounds(spanBoxes(page, PAGE_H), PAGE_W, 150)).toEqual({ left: 54, right: 311 });
  });

  it("keeps the columns apart when the second one holds only a few lines", () => {
    const page = twoColumnPage(50, 3);
    expect(detectColumnBounds(spanBoxes(page, PAGE_H), PAGE_W, 420)).toEqual({ left: 333, right: 590 });
  });

  it("snaps to the nearest column when the tap lands off the type", () => {
    const boxes = spanBoxes(twoColumnPage(), PAGE_H);
    // In the gutter, in the outer margin: still a request to read that column.
    expect(detectColumnBounds(boxes, PAGE_W, 320)).toEqual({ left: 54, right: 311 });
    expect(detectColumnBounds(boxes, PAGE_W, 20)).toEqual({ left: 54, right: 311 });
    expect(detectColumnBounds(boxes, PAGE_W, 605)).toEqual({ left: 333, right: 590 });
  });

  it("finds the middle column of a three-column page", () => {
    const three: TextItem[] = [];
    for (let line = 0; line < 40; line++) {
      three.push(item(`a${line}`, 40, 640 - line * 10, 160));
      three.push(item(`b${line}`, 226, 640 - line * 10, 160));
      three.push(item(`c${line}`, 412, 640 - line * 10, 160));
    }
    expect(detectColumnBounds(spanBoxes(three, PAGE_H), PAGE_W, 300)).toEqual({ left: 226, right: 386 });
  });

  it("gives up when the run around the target is too narrow to be a column", () => {
    // Page numbers down the outer edge: real text, but nothing like a column.
    const margin = Array.from({ length: 30 }, (_, i) => item(`${i}`, 580, 700 - i * 20, 8));
    expect(detectColumnBounds(spanBoxes(margin, PAGE_H), PAGE_W, 584)).toBeNull();
  });

  it("skips past a band of line numbers to the column beside it", () => {
    const page = [...twoColumnPage(), ...Array.from({ length: 30 }, (_, i) => item(`${i}`, 30, 640 - i * 17, 8))];
    expect(detectColumnBounds(spanBoxes(page, PAGE_H), PAGE_W, 32)).toEqual({ left: 54, right: 311 });
  });
});

describe("columnFitZoom", () => {
  it("scales a two-column page so one column fills a phone", () => {
    const zoom = columnFitZoom({ columnWidth: 257, pageWidth: 612, fitWidth: 390 });
    expect(zoom).toBeCloseTo(2.31, 2);
    // The column, drawn at that zoom, lands inside the screen.
    expect((257 / 612) * 390 * zoom).toBeLessThanOrEqual(390);
    expect((257 / 612) * 390 * zoom).toBeGreaterThan(360);
  });

  it("crops the margins of a single-column page rather than fitting the paper", () => {
    // The measure is 504pt of a 612pt page, so filling the screen with the text
    // costs only the margins — worth having on a phone.
    expect(columnFitZoom({ columnWidth: 504, pageWidth: 612, fitWidth: 390 })).toBeCloseTo(1.18, 2);
  });

  it("never zooms out below fit-width", () => {
    expect(columnFitZoom({ columnWidth: 612, pageWidth: 612, fitWidth: 390 })).toBe(1);
    expect(columnFitZoom({ columnWidth: 700, pageWidth: 612, fitWidth: 390 })).toBe(1);
  });

  it("caps the zoom so a narrow column cannot blow up the canvas", () => {
    expect(columnFitZoom({ columnWidth: 40, pageWidth: 612, fitWidth: 390, maxZoom: 3 })).toBe(3);
  });

  it("is inert on nonsense input", () => {
    expect(columnFitZoom({ columnWidth: 0, pageWidth: 612, fitWidth: 390 })).toBe(1);
    expect(columnFitZoom({ columnWidth: 257, pageWidth: 0, fitWidth: 390 })).toBe(1);
    expect(columnFitZoom({ columnWidth: 257, pageWidth: 612, fitWidth: 0 })).toBe(1);
  });
});
