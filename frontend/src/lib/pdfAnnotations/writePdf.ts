import { accentRgb, colorDef, type AnnotationStyle, type HighlightColor } from "../highlights";
import { quadRect, unionRects, type Quad, type Rect } from "./geometry";

/**
 * Write annotations into a PDF as standard markup annotations, so the file
 * opens in any reader (Acrobat, Preview, Zotero, a browser) with the marks and
 * their notes in place, and still editable there.
 *
 * Each style maps to the annotation type readers already know: a fill is a
 * /Highlight, a rule under the text an /Underline, a line through it a
 * /StrikeOut, and an outline a /Square per line of text. Every annotation
 * carries its own appearance stream as well, because a reader that does not
 * synthesise one (several mobile viewers) would otherwise show nothing.
 */

export interface AnnotationToWrite {
  id: string;
  style: AnnotationStyle;
  color: HighlightColor;
  note: string;
  author?: string;
  createdAt?: string;
  updatedAt?: string;
  /** One quad per line of marked text, in the page's user space. */
  quads: Quad[];
}

interface WriteOptions {
  /**
   * Annotations already in the file to leave out of the result, as PDF object
   * numbers per 1-based page: the ones the annotations being written replace.
   */
  remove?: Map<number, Set<number>>;
}

/** The file cannot be rewritten: it is encrypted with a password we don't have.
 *  download.ts recognises it by `name`, since it only loads this module lazily. */
class ProtectedPdfError extends Error {
  constructor() {
    super("This PDF is password-protected, so annotations can't be written into it.");
    this.name = "ProtectedPdfError";
  }
}

const num = (n: number) => (Math.round(n * 100) / 100).toString();
const pad = (r: Rect, by: number): Rect => ({ minX: r.minX - by, minY: r.minY - by, maxX: r.maxX + by, maxY: r.maxY + by });
const rectArray = (r: Rect) => [r.minX, r.minY, r.maxX, r.maxY].map((n) => Math.round(n * 100) / 100);

/** A point `t` of the way from the bottom edge of a quad to its top edge, at each end. */
function crossLine(q: Quad, t: number): [number, number, number, number] {
  return [
    q[0] + (q[6] - q[0]) * t, q[1] + (q[7] - q[1]) * t,
    q[2] + (q[4] - q[2]) * t, q[3] + (q[5] - q[3]) * t,
  ];
}

const quadHeight = (q: Quad) => Math.hypot(q[6] - q[0], q[7] - q[1]);

/** Stroke width for a rule on text of this height: visible on 6pt footnotes, not heavy on a title. */
const ruleWidth = (q: Quad) => Math.max(0.6, Math.min(1.8, quadHeight(q) * 0.07));

function appearance(style: AnnotationStyle, color: HighlightColor, quads: Quad[]): string {
  if (style === "highlight") {
    const [r, g, b] = colorDef(color).tint;
    const paths = quads.map((q) =>
      `${num(q[0])} ${num(q[1])} m ${num(q[2])} ${num(q[3])} l ${num(q[4])} ${num(q[5])} l ${num(q[6])} ${num(q[7])} l h`);
    return `/GS0 gs\n${num(r)} ${num(g)} ${num(b)} rg\n${paths.join("\n")}\nf`;
  }
  const [r, g, b] = accentRgb(color);
  if (style === "box") {
    const rects = quads.map((q) => {
      const box = quadRect(q);
      return `${num(box.minX)} ${num(box.minY)} ${num(box.maxX - box.minX)} ${num(box.maxY - box.minY)} re`;
    });
    return `${num(r)} ${num(g)} ${num(b)} RG\n1 w\n${rects.join("\n")}\nS`;
  }
  // The baseline sits about a fifth of the way up the quad; an underline goes
  // just beneath it, a strikethrough through the middle of the x-height.
  const at = style === "underline" ? 0.1 : 0.45;
  const lines = quads.map((q) => {
    const [x1, y1, x2, y2] = crossLine(q, at);
    return `${num(ruleWidth(q))} w\n${num(x1)} ${num(y1)} m ${num(x2)} ${num(y2)} l S`;
  });
  return `${num(r)} ${num(g)} ${num(b)} RG\n${lines.join("\n")}`;
}

const SUBTYPE: Record<AnnotationStyle, string> = {
  highlight: "Highlight",
  underline: "Underline",
  strikethrough: "StrikeOut",
  box: "Square",
};

function parseDate(iso: string | undefined): Date | null {
  if (!iso) return null;
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? null : d;
}

/**
 * Return a copy of `source` with `pages` (annotations per 1-based page number)
 * written into it. The original bytes are not modified.
 */
export async function writeAnnotatedPdf(
  source: Uint8Array | ArrayBuffer,
  pages: Map<number, AnnotationToWrite[]>,
  options: WriteOptions = {},
): Promise<Uint8Array> {
  const { PDFDocument, PDFHexString, PDFString, PDFRef, PDFDict, PDFName } = await import("@cantoo/pdf-lib");

  let doc: Awaited<ReturnType<typeof PDFDocument.load>>;
  try {
    doc = await PDFDocument.load(source, { updateMetadata: false });
  } catch (err) {
    // Papers are sometimes "protected" with an empty user password, which only
    // restricts editing in readers that honour it; a real password we can't guess.
    if (!/encrypt|password/i.test(err instanceof Error ? err.message : "")) throw err;
    try {
      doc = await PDFDocument.load(source, { updateMetadata: false, password: "" });
    } catch {
      throw new ProtectedPdfError();
    }
  }
  const context = doc.context;
  const pdfPages = doc.getPages();

  for (const [pageNumber, objectNumbers] of options.remove ?? []) {
    const page = pdfPages[pageNumber - 1];
    const annots = page?.node.Annots();
    if (!annots || objectNumbers.size === 0) continue;
    // A removed annotation takes its popup window with it.
    const doomed = new Set(objectNumbers);
    for (let i = 0; i < annots.size(); i++) {
      const ref = annots.get(i);
      if (!(ref instanceof PDFRef) || !objectNumbers.has(ref.objectNumber)) continue;
      const dict = context.lookup(ref);
      const popup = dict instanceof PDFDict ? dict.get(PDFName.of("Popup")) : undefined;
      if (popup instanceof PDFRef) doomed.add(popup.objectNumber);
    }
    for (let i = annots.size() - 1; i >= 0; i--) {
      const ref = annots.get(i);
      if (ref instanceof PDFRef && doomed.has(ref.objectNumber)) annots.remove(i);
    }
  }

  const multiply = context.register(context.obj({ Type: "ExtGState", BM: "Multiply" }));

  for (const [pageNumber, annotations] of pages) {
    const page = pdfPages[pageNumber - 1];
    if (!page) continue;
    for (const annotation of annotations) {
      if (annotation.quads.length === 0) continue;
      const created = parseDate(annotation.createdAt);
      const modified = parseDate(annotation.updatedAt) ?? created ?? new Date();
      // A box has no multi-line form in PDF, so it is one /Square per line;
      // only the first carries the note, or it would be repeated on each.
      const parts: Quad[][] = annotation.style === "box" ? annotation.quads.map((q) => [q]) : [annotation.quads];
      parts.forEach((quads, partIndex) => {
        const bounds = pad(unionRects(quads.map(quadRect))!, annotation.style === "box" ? 1.5 : 1);
        const stream = context.register(context.stream(appearance(annotation.style, annotation.color, quads), {
          Type: "XObject",
          Subtype: "Form",
          FormType: 1,
          BBox: rectArray(bounds),
          ...(annotation.style === "highlight" ? { Resources: { ExtGState: { GS0: multiply } } } : {}),
        }));
        const [r, g, b] = annotation.style === "highlight" ? colorDef(annotation.color).tint : accentRgb(annotation.color);
        const dict = context.obj({
          Type: "Annot",
          Subtype: SUBTYPE[annotation.style],
          Rect: rectArray(bounds),
          C: [r, g, b].map((n) => Math.round(n * 1000) / 1000),
          F: 4,
          P: page.ref,
          AP: { N: stream },
          NM: PDFString.of(`${annotation.id}${parts.length > 1 ? `-${partIndex + 1}` : ""}`),
          M: PDFString.fromDate(modified),
          ...(created ? { CreationDate: PDFString.fromDate(created) } : {}),
          ...(annotation.author ? { T: PDFHexString.fromText(annotation.author) } : {}),
          ...(annotation.note.trim() && partIndex === 0 ? { Contents: PDFHexString.fromText(annotation.note.trim()) } : {}),
          ...(annotation.style === "box"
            ? { BS: { W: 1 } }
            : {
                // Top-left, top-right, bottom-left, bottom-right: the order
                // Acrobat writes and every reader expects, whatever the spec says.
                QuadPoints: quads.flatMap((q) => [q[6], q[7], q[4], q[5], q[0], q[1], q[2], q[3]]).map((n) => Math.round(n * 100) / 100),
              }),
        });
        page.node.addAnnot(context.register(dict));
      });
    }
  }

  return doc.save();
}
