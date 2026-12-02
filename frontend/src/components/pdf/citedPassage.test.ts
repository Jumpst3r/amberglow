import { describe, expect, it } from "vitest";
import { blockOutline, passageBlocks, rotationTransform, roundedPath } from "./citedPassage";
import type { TextSpanBox } from "./columnZoom";

/** A word on a line of a 10pt-leading column. */
const run = (x0: number, x1: number, line: number, col = 0): TextSpanBox => ({
  x0: x0 + col * 300,
  x1: x1 + col * 300,
  top: 100 + line * 12,
  height: 10,
});

describe("passageBlocks", () => {
  it("joins the words of consecutive lines into one block", () => {
    const boxes = [run(50, 90, 0), run(95, 250, 0), run(40, 250, 1), run(40, 120, 2)];
    const blocks = passageBlocks(boxes, [0, 1, 2, 3]);
    expect(blocks).toHaveLength(1);
    expect(blocks[0].lines).toHaveLength(3);
    expect(blocks[0].x0).toBe(40);
    expect(blocks[0].x1).toBe(250);
  });

  it("keeps a passage that crosses into the next column as two blocks", () => {
    const boxes = [run(40, 250, 30), run(40, 250, 31), run(40, 250, 0, 1), run(40, 150, 1, 1)];
    const blocks = passageBlocks(boxes, [0, 1, 2, 3]);
    expect(blocks).toHaveLength(2);
    expect(blocks.map((b) => b.lines.length)).toEqual([2, 2]);
  });

  it("does not merge runs at the same height in different columns into one line", () => {
    const boxes = [run(40, 250, 0), run(40, 250, 0, 1)];
    expect(passageBlocks(boxes, [0, 1])).toHaveLength(2);
  });

  it("skips runs without geometry", () => {
    expect(passageBlocks([null, run(40, 90, 0)], [0, 1, 7])).toHaveLength(1);
    expect(passageBlocks([null], [0])).toEqual([]);
  });
});

describe("blockOutline", () => {
  const pad = { x: 0, y: 0 };

  it("is a rectangle for a single line", () => {
    const [block] = passageBlocks([run(60, 200, 0)], [0]);
    expect(blockOutline(block, pad)).toEqual([[[60, 100], [200, 100], [200, 112.4], [60, 112.4]]]);
  });

  it("follows a passage that starts and stops part-way across a line", () => {
    const [block] = passageBlocks([run(120, 250, 0), run(40, 250, 1), run(40, 150, 2)], [0, 1, 2]);
    const [shape] = blockOutline(block, pad);
    expect(shape).toHaveLength(8);
    expect(shape[0]).toEqual([120, 100]);
  });

  it("squares lines that end within a word of the edge up to it", () => {
    const [block] = passageBlocks([run(42, 250, 0), run(40, 248, 1)], [0, 1]);
    expect(blockOutline(block, pad)[0]).toHaveLength(4);
  });

  it("splits two lines that do not overlap instead of drawing a bow-tie", () => {
    const lines = [{ x0: 200, x1: 250, top: 100, bottom: 110 }, { x0: 40, x1: 90, top: 112, bottom: 122 }];
    const block = { x0: 40, x1: 250, top: 100, bottom: 122, lines, lineHeight: 10 };
    expect(blockOutline(block, pad)).toHaveLength(2);
  });
});

describe("roundedPath", () => {
  it("draws a closed path with one curve per corner", () => {
    const d = roundedPath([[0, 0], [10, 0], [10, 10], [0, 10]], 2);
    expect(d.startsWith("M")).toBe(true);
    expect(d.endsWith("Z")).toBe(true);
    expect(d.match(/Q/g)).toHaveLength(4);
  });
});

describe("rotationTransform", () => {
  it("swaps the page's sides for a quarter turn", () => {
    expect(rotationTransform(90, 600, 800)).toMatchObject({ width: 800, height: 600 });
    expect(rotationTransform(0, 600, 800).transform).toBeUndefined();
  });
});
