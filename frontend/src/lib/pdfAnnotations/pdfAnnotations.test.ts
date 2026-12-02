import { describe, expect, it } from "vitest";
import { PDFDocument, PDFName, PDFDict, PDFArray } from "@cantoo/pdf-lib";

import { findMatchingItemRanges } from "../../components/pdf/textMatching";
import type { TextItem } from "../../components/pdf/types";
import {
  nearestHighlightColor,
  quadRect,
  rangesToQuads,
  rectsToRanges,
  textOfRanges,
  type PdfTextItem,
} from "./geometry";
import { convertPageAnnotations, splitEmbedded, type RawPdfAnnotation } from "./readPdf";
import { writeAnnotatedPdf } from "./writePdf";

/** A line of 10pt text: each character 5 units wide, baseline at `y`. */
function line(str: string, x: number, y: number, hasEOL = false): PdfTextItem {
  return { str, transform: [10, 0, 0, 10, x, y], width: str.length * 5, height: 10, hasEOL };
}

const page: PdfTextItem[] = [
  line("Retrieval grounds a model's answers in", 50, 700, true),
  line("passages, which reduces unsupported claims.", 50, 688, true),
  line("We evaluate three strategies.", 50, 676),
];

const rangesFor = (text: string) => findMatchingItemRanges(page as unknown as TextItem[], text);

describe("rangesToQuads", () => {
  it("covers exactly the selected characters of a line", () => {
    const quads = rangesToQuads(page, rangesFor("reduces unsupported"));
    expect(quads).toHaveLength(1);
    const rect = quadRect(quads[0]);
    // "passages, which " is 16 characters at 5 units each.
    expect(rect.minX).toBeCloseTo(50 + 16 * 5);
    expect(rect.maxX).toBeCloseTo(50 + (16 + "reduces unsupported".length) * 5);
    expect(rect.minY).toBeLessThan(688);
    expect(rect.maxY).toBeGreaterThan(688 + 6);
  });

  it("gives one quad per line for a selection that wraps", () => {
    const quads = rangesToQuads(page, rangesFor("answers in passages, which"));
    expect(quads).toHaveLength(2);
    expect(quadRect(quads[0]).maxY).toBeGreaterThan(quadRect(quads[1]).maxY);
  });

  it("merges neighbouring items on one line into a single quad", () => {
    const split = [line("alpha ", 50, 500), line("beta", 80, 500)];
    const quads = rangesToQuads(split, new Map([[0, [0, 6]], [1, [0, 4]]]));
    expect(quads).toHaveLength(1);
    expect(quadRect(quads[0]).maxX).toBeCloseTo(100);
  });

  it("follows rotated text", () => {
    const vertical: PdfTextItem = { str: "abcd", transform: [0, 10, -10, 0, 100, 100], width: 20, height: 10 };
    const rect = quadRect(rangesToQuads([vertical], new Map([[0, [0, 4]]]))[0]);
    expect(rect.maxY - rect.minY).toBeCloseTo(20);
    expect(rect.maxX - rect.minX).toBeCloseTo(10.4);
  });
});

describe("rectsToRanges", () => {
  it("reads back the characters a quad was written for", () => {
    for (const text of ["reduces unsupported", "answers in passages, which", "three strategies"]) {
      const quads = rangesToQuads(page, rangesFor(text));
      const back = rectsToRanges(page, quads.map(quadRect));
      expect(textOfRanges(page, back)).toBe(text);
    }
  });

  it("does not pick up the line above or below", () => {
    const back = rectsToRanges(page, [{ minX: 40, maxX: 400, minY: 685, maxY: 697 }]);
    expect([...back.keys()]).toEqual([1]);
  });
});

describe("nearestHighlightColor", () => {
  it("maps the colours other apps use onto the palette", () => {
    expect(nearestHighlightColor([255, 255, 0])).toBe("amber");
    expect(nearestHighlightColor([255, 165, 0])).toBe("amber");
    expect(nearestHighlightColor([0, 200, 0])).toBe("green");
    expect(nearestHighlightColor([0, 102, 255])).toBe("blue");
    expect(nearestHighlightColor([255, 0, 0])).toBe("red");
    expect(nearestHighlightColor([160, 60, 255])).toBe("purple");
    expect(nearestHighlightColor([0, 190, 190])).toBe("teal");
    expect(nearestHighlightColor(null)).toBe("amber");
    expect(nearestHighlightColor([128, 128, 128])).toBe("amber");
  });
});

describe("convertPageAnnotations", () => {
  const quadFor = (text: string) => {
    const r = quadRect(rangesToQuads(page, rangesFor(text))[0]);
    return [r.minX, r.maxY, r.maxX, r.maxY, r.minX, r.minY, r.maxX, r.minY];
  };

  it("turns text markup into annotations with their notes", () => {
    const raw: RawPdfAnnotation[] = [
      { id: "10R", subtype: "Highlight", quadPoints: quadFor("reduces unsupported claims"), color: [255, 255, 0], contentsObj: { str: "key claim" }, titleObj: { str: "Ada" } },
      { id: "11R", subtype: "StrikeOut", quadPoints: quadFor("three strategies"), color: [255, 0, 0] },
      { id: "12R", subtype: "Squiggly", quadPoints: quadFor("grounds a model"), color: [0, 0, 255] },
      { id: "13R", subtype: "Link" },
    ];
    const out = convertPageAnnotations(3, raw, page);
    expect(out.map((a) => [a.style, a.color, a.selectedText, a.note])).toEqual([
      ["highlight", "amber", "reduces unsupported claims", "key claim"],
      ["strikethrough", "red", "three strategies", ""],
      ["underline", "blue", "grounds a model", ""],
    ]);
    expect(out[0]).toMatchObject({ pageNumber: 3, author: "Ada", sourceIds: ["10R"] });
    expect(out[0].contextBefore.trimEnd().endsWith("passages, which")).toBe(true);
  });

  it("folds replies into the note of the annotation they answer", () => {
    const out = convertPageAnnotations(1, [
      { id: "1R", subtype: "Highlight", quadPoints: quadFor("three strategies"), contentsObj: { str: "why three?" } },
      { id: "2R", subtype: "Text", rect: [0, 0, 10, 10], inReplyTo: "1R", contentsObj: { str: "see §3" }, titleObj: { str: "Bo" } },
    ], page);
    expect(out).toHaveLength(1);
    expect(out[0].note).toBe("why three?\n\nBo: see §3");
  });

  it("anchors a sticky note to the line beside it, and drops an empty one", () => {
    const out = convertPageAnnotations(1, [
      { id: "1R", subtype: "Text", rect: [20, 684, 36, 700], contentsObj: { str: "revisit" } },
      { id: "2R", subtype: "Text", rect: [20, 684, 36, 700] },
    ], page);
    expect(out).toHaveLength(1);
    expect(out[0]).toMatchObject({ style: "underline", note: "revisit" });
    expect(out[0].selectedText).toContain("passages, which reduces");
  });

  it("leaves out markup with no text under it", () => {
    expect(convertPageAnnotations(1, [{ id: "1R", subtype: "Highlight", rect: [50, 100, 200, 112] }], page)).toEqual([]);
  });

  it("rejoins a box that was written as one rectangle per line", () => {
    const rectOf = (text: string) => { const r = quadRect(rangesToQuads(page, rangesFor(text))[0]); return [r.minX - 1.5, r.minY - 1.5, r.maxX + 1.5, r.maxY + 1.5]; };
    const out = convertPageAnnotations(1, [
      { id: "1R", subtype: "Square", rect: rectOf("answers in"), modificationDate: "D:20260101", contentsObj: { str: "n" } },
      { id: "2R", subtype: "Square", rect: rectOf("passages, which"), modificationDate: "D:20260101" },
      { id: "3R", subtype: "Square", rect: rectOf("three strategies"), modificationDate: "D:20260202" },
    ], page);
    expect(out.map((a) => [a.style, a.selectedText, a.sourceIds])).toEqual([
      ["box", "answers in passages, which", ["1R", "2R"]],
      ["box", "three strategies", ["3R"]],
    ]);
  });
});

describe("splitEmbedded", () => {
  const embedded = (pageNumber: number, selectedText: string) => ({
    sourceIds: ["1R"], pageNumber, style: "highlight" as const, color: "amber" as const, note: "", selectedText, contextBefore: "", contextAfter: "", author: "",
  });

  it("treats an annotation the reader already has as superseded, whatever its colour or note", () => {
    const { fresh, superseded } = splitEmbedded(
      [embedded(1, "reduces unsupported claims"), embedded(2, "reduces unsupported claims"), embedded(1, "three strategies")],
      [{ page_number: 1, selected_text: "Reduces  unsupported claims." }],
    );
    expect(superseded.map((a) => a.pageNumber)).toEqual([1]);
    expect(fresh.map((a) => [a.pageNumber, a.selectedText])).toEqual([[2, "reduces unsupported claims"], [1, "three strategies"]]);
  });

  it("matches one to one, so a phrase marked twice needs two annotations", () => {
    const { fresh, superseded } = splitEmbedded(
      [embedded(1, "the model"), embedded(1, "the model")],
      [{ page_number: 1, selected_text: "the model" }],
    );
    expect(superseded).toHaveLength(1);
    expect(fresh).toHaveLength(1);
  });
});

describe("writeAnnotatedPdf", () => {
  async function blank(): Promise<Uint8Array> {
    const doc = await PDFDocument.create();
    doc.addPage([612, 792]);
    doc.addPage([612, 792]);
    return doc.save();
  }

  function annots(doc: PDFDocument, pageIndex: number): PDFDict[] {
    const list = doc.getPage(pageIndex).node.Annots();
    return list ? list.asArray().map((ref) => doc.context.lookup(ref, PDFDict)) : [];
  }
  const name = (dict: PDFDict, key: string) => dict.get(PDFName.of(key))?.toString();

  it("writes each style as the standard annotation type, with note, author and appearance", async () => {
    const quads = rangesToQuads(page, rangesFor("answers in passages, which"));
    const out = await writeAnnotatedPdf(await blank(), new Map([
      [1, [
        { id: "a", style: "highlight", color: "amber", note: "ünïcode ✓", author: "Ada", createdAt: "2026-01-02T03:04:05Z", quads },
        { id: "b", style: "underline", color: "teal", note: "", quads },
        { id: "c", style: "strikethrough", color: "red", note: "", quads },
      ]],
      [2, [{ id: "d", style: "box", color: "blue", note: "boxed", quads }]],
    ]));
    const doc = await PDFDocument.load(out);
    const first = annots(doc, 0);
    expect(first.map((a) => name(a, "Subtype"))).toEqual(["/Highlight", "/Underline", "/StrikeOut"]);
    const highlight = first[0];
    expect((highlight.get(PDFName.of("QuadPoints")) as PDFArray).size()).toBe(16);
    expect(highlight.lookup(PDFName.of("Contents"))?.toString()).toBeTruthy();
    expect((highlight.lookup(PDFName.of("Contents")) as unknown as { decodeText(): string }).decodeText()).toBe("ünïcode ✓");
    expect((highlight.lookup(PDFName.of("T")) as unknown as { decodeText(): string }).decodeText()).toBe("Ada");
    expect(highlight.lookup(PDFName.of("AP"), PDFDict).get(PDFName.of("N"))).toBeTruthy();
    expect(first[1].has(PDFName.of("Contents"))).toBe(false);

    // A box is one rectangle per line; only the first carries the note.
    const boxes = annots(doc, 1);
    expect(boxes.map((a) => name(a, "Subtype"))).toEqual(["/Square", "/Square"]);
    expect(boxes.map((a) => a.has(PDFName.of("Contents")))).toEqual([true, false]);
  });

  it("leaves the source untouched and drops the annotations it is told to replace", async () => {
    const source = await blank();
    const before = source.slice();
    const quads = rangesToQuads(page, rangesFor("three strategies"));
    const once = await writeAnnotatedPdf(source, new Map([[1, [{ id: "old", style: "highlight", color: "amber", note: "", quads }]]]));
    expect(source).toEqual(before);

    const loaded = await PDFDocument.load(once);
    const ref = loaded.getPage(0).node.Annots()!.get(0) as unknown as { objectNumber: number };
    const twice = await writeAnnotatedPdf(once, new Map([[1, [{ id: "new", style: "underline", color: "green", note: "", quads }]]]), {
      remove: new Map([[1, new Set([ref.objectNumber])]]),
    });
    const result = annots(await PDFDocument.load(twice), 0);
    expect(result.map((a) => name(a, "Subtype"))).toEqual(["/Underline"]);
  });
});
