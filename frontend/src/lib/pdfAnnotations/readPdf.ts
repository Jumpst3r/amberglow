import type { AnnotationStyle, Highlight, HighlightColor } from "../highlights";
import { compress } from "../../components/pdf/textMatching";
import {
  contextOfRanges,
  nearestHighlightColor,
  nearestLineRanges,
  rectsToRanges,
  textOfRanges,
  type FontFamilies,
  type MeasureText,
  type PdfTextItem,
  type Rect,
} from "./geometry";

/**
 * Turn the annotations a PDF already carries (made in Acrobat, Preview, Zotero,
 * a tablet reader, or exported from here) into the app's own: a run of page
 * text, how it is marked, and a note.
 */

/** The fields of a pdf.js annotation (`page.getAnnotations()`) this module reads. */
export interface RawPdfAnnotation {
  id: string;
  subtype: string;
  rect?: ArrayLike<number> | null;
  /** Eight numbers per quadrilateral. */
  quadPoints?: ArrayLike<number> | null;
  /** RGB, 0–255. */
  color?: ArrayLike<number> | null;
  contentsObj?: { str?: string } | null;
  titleObj?: { str?: string } | null;
  inReplyTo?: string | null;
  modificationDate?: string | null;
}

/** An annotation read from a PDF, anchored to the page text it marks. */
export interface EmbeddedAnnotation {
  /** pdf.js ids of the annotation(s) in the file this was read from. */
  sourceIds: string[];
  pageNumber: number;
  style: AnnotationStyle;
  color: HighlightColor;
  note: string;
  selectedText: string;
  contextBefore: string;
  contextAfter: string;
  author: string;
}

const CONTEXT_LENGTH = 80;
/** A rectangle drawn round more text than this is framing a figure or a page, not marking a passage. */
const MAX_BOX_TEXT = 400;

const TEXT_MARKUP: Record<string, AnnotationStyle> = {
  Highlight: "highlight",
  Underline: "underline",
  Squiggly: "underline",
  StrikeOut: "strikethrough",
};

/** Annotation types that can become one of ours. */
export function isImportableSubtype(subtype: string): boolean {
  return subtype in TEXT_MARKUP || subtype === "Square" || subtype === "Text" || subtype === "FreeText";
}

function toRect(values: ArrayLike<number>, offset = 0, count = 4): Rect {
  let minX = Infinity;
  let minY = Infinity;
  let maxX = -Infinity;
  let maxY = -Infinity;
  for (let i = offset; i + 1 < offset + count; i += 2) {
    minX = Math.min(minX, values[i]);
    maxX = Math.max(maxX, values[i]);
    minY = Math.min(minY, values[i + 1]);
    maxY = Math.max(maxY, values[i + 1]);
  }
  return { minX, minY, maxX, maxY };
}

function quadRects(annotation: RawPdfAnnotation): Rect[] {
  const qp = annotation.quadPoints;
  const rects: Rect[] = [];
  if (qp && qp.length >= 8 && typeof qp[0] === "number") {
    for (let i = 0; i + 7 < qp.length; i += 8) rects.push(toRect(qp, i, 8));
  }
  // Some writers leave QuadPoints out; the annotation's rectangle is then all there is.
  if (rects.length === 0 && annotation.rect && annotation.rect.length >= 4) rects.push(toRect(annotation.rect));
  return rects.filter((r) => Number.isFinite(r.minX) && r.maxX > r.minX && r.maxY > r.minY);
}

/**
 * Convert one page's annotations. `items` are the page's pdf.js text items;
 * annotations whose text can't be found (a highlight over a scanned image, a
 * drawing) are left out, since there would be nothing to anchor them to.
 */
export function convertPageAnnotations(
  pageNumber: number,
  raw: RawPdfAnnotation[],
  items: PdfTextItem[],
  measure?: MeasureText,
  families?: FontFamilies,
): EmbeddedAnnotation[] {
  // Replies are comments on another annotation: fold them into its note.
  const replies = new Map<string, string[]>();
  for (const a of raw) {
    const text = a.contentsObj?.str?.trim();
    if (!a.inReplyTo || !text) continue;
    const author = a.titleObj?.str?.trim();
    const list = replies.get(a.inReplyTo) ?? [];
    list.push(author ? `${author}: ${text}` : text);
    replies.set(a.inReplyTo, list);
  }

  interface Converted extends EmbeddedAnnotation { subtype: string; modified: string }
  const out: Converted[] = [];
  for (const a of raw) {
    if (a.inReplyTo || !isImportableSubtype(a.subtype)) continue;
    const note = [a.contentsObj?.str?.trim() ?? "", ...(replies.get(a.id) ?? [])].filter(Boolean).join("\n\n");
    let style: AnnotationStyle;
    let ranges;
    if (a.subtype in TEXT_MARKUP) {
      style = TEXT_MARKUP[a.subtype];
      ranges = rectsToRanges(items, quadRects(a), measure, families);
    } else if (a.subtype === "Square") {
      style = "box";
      // A frame is drawn with some air round the words; pull it in a little so
      // the comma or colon just outside it isn't taken for part of the passage.
      const frame = a.rect && a.rect.length >= 4 ? toRect(a.rect) : null;
      ranges = frame && frame.maxX - frame.minX > 4
        ? rectsToRanges(items, [{ ...frame, minX: frame.minX + 1.5, maxX: frame.maxX - 1.5 }], measure, families)
        : new Map();
    } else {
      // A sticky note or a typed comment marks a spot, not a passage. It only
      // exists for what it says, so one with nothing written is dropped.
      if (!note || !a.rect || a.rect.length < 4) continue;
      style = "underline";
      const r = toRect(a.rect);
      ranges = nearestLineRanges(items, (r.minX + r.maxX) / 2, (r.minY + r.maxY) / 2);
    }
    const selectedText = textOfRanges(items, ranges);
    if (compress(selectedText).length < 3) continue;
    if (style === "box" && selectedText.length > MAX_BOX_TEXT) continue;
    out.push({
      sourceIds: [a.id],
      pageNumber,
      style,
      color: nearestHighlightColor(a.color),
      note,
      selectedText,
      ...contextOfRanges(items, ranges, CONTEXT_LENGTH),
      author: a.titleObj?.str?.trim() ?? "",
      subtype: a.subtype,
      modified: a.modificationDate ?? "",
    });
  }

  // A box over several lines is written as one rectangle per line (PDF has no
  // multi-line rectangle). Rectangles made in the same instant, by the same
  // hand, in the same colour, one after another, are one box again.
  const merged: Converted[] = [];
  for (const a of out) {
    const prev = merged[merged.length - 1];
    if (
      prev && a.subtype === "Square" && prev.subtype === "Square" &&
      a.modified && a.modified === prev.modified &&
      a.color === prev.color && a.author === prev.author && !a.note
    ) {
      prev.sourceIds.push(...a.sourceIds);
      prev.selectedText = `${prev.selectedText} ${a.selectedText}`;
      prev.contextAfter = a.contextAfter;
      continue;
    }
    merged.push(a);
  }
  // eslint-disable-next-line @typescript-eslint/no-unused-vars
  return merged.map(({ subtype, modified, ...annotation }) => annotation);
}

/** True when two anchors on a page are the same passage, allowing for an edge character lost in extraction. */
function sameText(a: string, b: string): boolean {
  if (a === b) return true;
  const [short, long] = a.length <= b.length ? [a, b] : [b, a];
  return short.length >= 3 && short.length >= long.length * 0.85 && long.includes(short);
}

/**
 * Split the annotations found in a file into those the reader already has as
 * their own (`superseded`) and those they don't (`fresh`).
 *
 * Matched one to one on page and text, so a phrase highlighted twice on a page
 * needs two annotations to cover both. Colour, style and note are deliberately
 * not compared: once imported, an annotation can be recoloured or annotated
 * further and it is still the same mark.
 */
export function splitEmbedded(
  embedded: EmbeddedAnnotation[],
  highlights: Pick<Highlight, "page_number" | "selected_text">[],
): { fresh: EmbeddedAnnotation[]; superseded: EmbeddedAnnotation[] } {
  const byPage = new Map<number, Array<{ text: string; used: boolean }>>();
  for (const h of highlights) {
    const list = byPage.get(h.page_number) ?? [];
    list.push({ text: compress(h.selected_text), used: false });
    byPage.set(h.page_number, list);
  }
  const fresh: EmbeddedAnnotation[] = [];
  const superseded: EmbeddedAnnotation[] = [];
  for (const annotation of embedded) {
    const text = compress(annotation.selectedText);
    const match = byPage.get(annotation.pageNumber)?.find((c) => !c.used && sameText(c.text, text));
    if (match) { match.used = true; superseded.push(annotation); }
    else fresh.push(annotation);
  }
  return { fresh, superseded };
}
