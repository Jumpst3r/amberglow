/**
 * What a reader clicked when they clicked an internal PDF link.
 *
 * PDF links are transparent rectangles drawn over the page; the words they
 * cover live in the text layer underneath. pdf.js hands the click to the
 * viewer with only the destination, so this reads the rest from the DOM at
 * pointerdown: the exact characters under the rectangle (so "[3, 4]" with
 * only "4" linked yields 4, not 3), the page it is on, and the annotation id
 * that leads back to the link's named destination ("cite.vaswani2017").
 */

import { citationNumberFromText } from "./citationLinks";
import type { PdfDocument } from "./types";

export interface LinkSource {
  /** The text under the link rectangle. */
  text: string;
  /** The citation number that text names, if any. */
  number: number | null;
  /** 1-based page the link sits on. */
  pageNumber: number | null;
  /** pdf.js annotation id of the link, to look its destination name up. */
  annotationId: string | null;
  /** Where the link is on screen, for anchoring the card to it. */
  rect: { left: number; top: number; width: number; height: number };
  surface: "inline" | "reading";
}

function overlaps(a: DOMRect, b: DOMRect, slack: number): boolean {
  return a.right >= b.left - slack && a.left <= b.right + slack && a.bottom >= b.top - slack && a.top <= b.bottom + slack;
}

/** The characters of the text layer whose centre falls inside `rect`. */
function textUnder(page: Element, rect: DOMRect, slack: number): string {
  const spans = Array.from(page.querySelectorAll<HTMLElement>(".textLayer span"))
    .filter((el) => !el.querySelector("span") && overlaps(el.getBoundingClientRect(), rect, slack));
  const range = document.createRange();
  const out: string[] = [];
  for (const span of spans) {
    const walker = document.createTreeWalker(span, NodeFilter.SHOW_TEXT);
    let chunk = "";
    for (let node = walker.nextNode() as Text | null; node; node = walker.nextNode() as Text | null) {
      const value = node.data;
      for (let i = 0; i < value.length; i += 1) {
        range.setStart(node, i);
        range.setEnd(node, i + 1);
        const box = range.getBoundingClientRect();
        if (box.width === 0 && box.height === 0) continue;
        const cx = box.left + box.width / 2;
        const cy = box.top + box.height / 2;
        if (cx >= rect.left - slack && cx <= rect.right + slack && cy >= rect.top - slack && cy <= rect.bottom + slack) chunk += value[i];
      }
    }
    if (chunk) out.push(chunk);
  }
  range.detach();
  return out.join(" ").replace(/\s+/g, " ").trim();
}

export function readLinkSource(link: HTMLElement, surface: "inline" | "reading"): LinkSource {
  const box = link.getBoundingClientRect();
  const page = link.closest<HTMLElement>(".react-pdf__Page");
  const label = `${link.getAttribute("aria-label") ?? ""} ${link.getAttribute("title") ?? ""}`.trim();
  // Tight first; a hair wider only when the rectangle and the glyphs it was
  // drawn for disagree by a fraction of a pixel and nothing was caught.
  let text = page ? textUnder(page, box, 1) : "";
  if (!text && page) text = textUnder(page, box, 4);
  if (!text) text = label;
  const pageNumber = Number(page?.dataset.pageNumber);
  return {
    text,
    number: citationNumberFromText(text),
    pageNumber: Number.isFinite(pageNumber) && pageNumber > 0 ? pageNumber : null,
    annotationId: link.closest<HTMLElement>("[data-annotation-id]")?.dataset.annotationId ?? null,
    rect: { left: box.left, top: box.top, width: box.width, height: box.height },
    surface,
  };
}

/** The named destination ("cite.smith2020") of a link annotation, if it has one. */
export async function linkDestinationName(pdf: PdfDocument, pageNumber: number | null, annotationId: string | null): Promise<string | null> {
  if (!pageNumber || !annotationId) return null;
  try {
    const page = await pdf.getPage(pageNumber);
    const annotations = await page.getAnnotations() as Array<{ id?: string; dest?: unknown }>;
    const dest = annotations.find((annotation) => annotation.id === annotationId)?.dest;
    return typeof dest === "string" ? dest : null;
  } catch {
    return null;
  }
}
