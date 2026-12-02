import { pdfjs } from "react-pdf";
import { pdfDocumentOptions } from "../pdfWorker";

import { authFetch } from "../authFetch";
import {
  createHighlight,
  fetchHighlights,
  type AnnotationStyle,
  type Highlight,
  type HighlightColor,
} from "../highlights";
import { findMatchingItemRanges } from "../../components/pdf/textMatching";
import type { PdfDocument, TextItem } from "../../components/pdf/types";
import { contextOfRanges, measureWithCanvas, rangesToQuads, type FontFamilies, type PdfTextItem } from "./geometry";
import {
  convertPageAnnotations,
  isImportableSubtype,
  splitEmbedded,
  type EmbeddedAnnotation,
  type RawPdfAnnotation,
} from "./readPdf";
import { writeAnnotatedPdf, type AnnotationToWrite } from "./writePdf";

export { ProtectedPdfError } from "./writePdf";
export { splitEmbedded, type EmbeddedAnnotation } from "./readPdf";

/**
 * Annotations in and out of PDF files.
 *
 * Out: the paper as stored, with the reader's annotations written into it as
 * standard PDF annotations. In: the annotations a PDF already carries, as the
 * reader's own. The stored file itself is never changed by either, which is
 * what keeps "download the original" meaning exactly that.
 */


const CONTEXT_LENGTH = 80;

interface PageText {
  items: PdfTextItem[];
  families: FontFamilies;
}

async function pageText(pdf: PdfDocument, pageNumber: number): Promise<PageText> {
  const page = await pdf.getPage(pageNumber);
  const content = await page.getTextContent();
  const families = new Map<string, string>();
  for (const [name, style] of Object.entries(content.styles ?? {})) {
    if (style?.fontFamily) families.set(name, style.fontFamily);
  }
  // Filtered the same way the viewer filters them, so an item index means the
  // same item here as it does on screen.
  const items = content.items.filter((item) => "str" in item) as unknown as PdfTextItem[];
  return { items, families };
}

interface OpenedPdf {
  pdf: PdfDocument;
  close: () => void;
}

async function openPdf(data: ArrayBuffer): Promise<OpenedPdf> {
  // pdf.js takes ownership of the buffer it is given; hand it a copy.
  const task = pdfjs.getDocument({ data: new Uint8Array(data.slice(0)), worker: pdfDocumentOptions().worker });
  const pdf = (await task.promise) as unknown as PdfDocument;
  return { pdf, close: () => { void task.destroy().catch(() => {}); } };
}

// ── Reading ──────────────────────────────────────────────────────────────

/** Every annotation in `pdf` that can become one of ours, anchored to its page's text. */
export async function readEmbeddedAnnotations(
  pdf: PdfDocument,
  isCancelled: () => boolean = () => false,
): Promise<EmbeddedAnnotation[]> {
  const out: EmbeddedAnnotation[] = [];
  for (let pageNumber = 1; pageNumber <= pdf.numPages; pageNumber++) {
    if (isCancelled()) return [];
    const page = await pdf.getPage(pageNumber);
    const raw = (await page.getAnnotations()) as unknown as RawPdfAnnotation[];
    if (!raw.some((a) => isImportableSubtype(a.subtype))) continue;
    const { items, families } = await pageText(pdf, pageNumber);
    out.push(...convertPageAnnotations(pageNumber, raw, items, measureWithCanvas, families));
  }
  return out;
}

export interface ImportPlan {
  /** Annotations to create. */
  fresh: EmbeddedAnnotation[];
  /** Found in the file, but the reader already has them. */
  alreadyPresent: number;
  /** Found in the file, but their text is not on that page of this paper. */
  unplaced: number;
}

/**
 * Read the annotations out of a PDF the reader picked (their marked-up copy of
 * a paper) and place them on the stored paper `docId`.
 *
 * The file is usually the same paper, so each annotation is looked for on the
 * page it came from. One whose text isn't there (another edition, another
 * paper altogether) is counted and left out rather than pinned to the wrong words.
 */
export async function planImportFromFile(docId: string, file: File, existing: Highlight[]): Promise<ImportPlan> {
  const source = await openPdf(await file.arrayBuffer());
  try {
    const found = await readEmbeddedAnnotations(source.pdf);
    if (found.length === 0) return { fresh: [], alreadyPresent: 0, unplaced: 0 };

    const res = await authFetch(`/api/documents/${docId}/view`, { credentials: "include" });
    if (!res.ok) throw new Error(`Couldn't load the paper (${res.status}).`);
    const opened = await openPdf(await res.arrayBuffer());
    const target = opened.pdf;
    try {
      const placed: EmbeddedAnnotation[] = [];
      const pages = new Map<number, PageText>();
      for (const annotation of found) {
        if (annotation.pageNumber > target.numPages) continue;
        let text = pages.get(annotation.pageNumber);
        if (!text) { text = await pageText(target, annotation.pageNumber); pages.set(annotation.pageNumber, text); }
        const ranges = findMatchingItemRanges(text.items as unknown as TextItem[], annotation.selectedText, {
          contextBefore: annotation.contextBefore,
          contextAfter: annotation.contextAfter,
        });
        if (ranges.size === 0) continue;
        placed.push({ ...annotation, ...contextOfRanges(text.items, ranges, CONTEXT_LENGTH) });
      }
      const { fresh, superseded } = splitEmbedded(placed, existing);
      return { fresh, alreadyPresent: superseded.length, unplaced: found.length - placed.length };
    } finally {
      opened.close();
    }
  } finally {
    source.close();
  }
}

const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

/**
 * Save imported annotations as the reader's own. Sequential, and patient with
 * the write rate limit: a heavily marked-up book is a few hundred requests.
 */
export async function saveImportedAnnotations(
  docId: string,
  annotations: EmbeddedAnnotation[],
  onProgress?: (done: number, total: number) => void,
): Promise<Highlight[]> {
  const created: Highlight[] = [];
  for (let i = 0; i < annotations.length; i++) {
    const a = annotations[i];
    const payload = {
      document_id: docId,
      selected_text: a.selectedText,
      color: a.color as HighlightColor,
      style: a.style as AnnotationStyle,
      note: a.note,
      page_number: a.pageNumber,
      context_before: a.contextBefore,
      context_after: a.contextAfter,
    };
    let saved: Highlight | null = null;
    for (let attempt = 0; attempt < 4 && !saved; attempt++) {
      if (attempt > 0) await wait(1500 * attempt);
      saved = await createHighlight(payload).catch(() => null);
    }
    if (saved) created.push(saved);
    onProgress?.(i + 1, annotations.length);
  }
  return created;
}

// ── Writing ──────────────────────────────────────────────────────────────

function fileNameFrom(res: Response, fallback: string): string {
  const header = res.headers.get("Content-Disposition") ?? "";
  const star = /filename\*\s*=\s*(?:utf-8|UTF-8)''([^;]+)/.exec(header)?.[1];
  if (star) {
    try { return decodeURIComponent(star); } catch { /* fall through */ }
  }
  return /filename\s*=\s*"((?:[^"\\]|\\.)*)"/.exec(header)?.[1]?.replace(/\\(.)/g, "$1")
    ?? /filename\s*=\s*([^;]+)/.exec(header)?.[1]?.trim()
    ?? fallback;
}

export interface AnnotatedPdf {
  bytes: Uint8Array;
  fileName: string;
  /** Annotations written into the file. */
  written: number;
  /** Annotations whose text could not be found on their page, and so were left out. */
  skipped: number;
}

/**
 * Build the paper `docId` with `highlights` written into it. With no
 * `highlights` given, the reader's saved ones are fetched.
 */
export async function buildAnnotatedPdf(docId: string, highlights?: Highlight[]): Promise<AnnotatedPdf> {
  const [res, all] = await Promise.all([
    authFetch(`/api/documents/${docId}/download`, { credentials: "include" }),
    highlights ? Promise.resolve(highlights) : fetchHighlights(docId),
  ]);
  if (!res.ok) throw new Error(`Couldn't download the PDF (${res.status}).`);
  const original = fileNameFrom(res, "paper.pdf");
  const fileName = `${original.replace(/\.pdf$/i, "")} (annotated).pdf`;
  const data = await res.arrayBuffer();
  // Unsaved optimistic records have nothing final to export yet.
  const saved = all.filter((h) => !h.id.startsWith("tmp-"));

  const opened = await openPdf(data);
  const pdf = opened.pdf;
  try {
    const pages = new Map<number, AnnotationToWrite[]>();
    let written = 0;
    let skipped = 0;
    const byPage = new Map<number, Highlight[]>();
    for (const h of saved) {
      const list = byPage.get(h.page_number) ?? [];
      list.push(h);
      byPage.set(h.page_number, list);
    }
    for (const [pageNumber, list] of [...byPage].sort((a, b) => a[0] - b[0])) {
      if (pageNumber < 1 || pageNumber > pdf.numPages) { skipped += list.length; continue; }
      const { items, families } = await pageText(pdf, pageNumber);
      const out: AnnotationToWrite[] = [];
      for (const h of list.sort((a, b) => a.created_at.localeCompare(b.created_at))) {
        const ranges = findMatchingItemRanges(items as unknown as TextItem[], h.selected_text, {
          contextBefore: h.context_before,
          contextAfter: h.context_after,
        });
        const quads = rangesToQuads(items, ranges, measureWithCanvas, families);
        if (quads.length === 0) { skipped++; continue; }
        out.push({
          id: h.id,
          style: h.style,
          color: h.color,
          note: h.note ?? "",
          author: h.user_name || undefined,
          createdAt: h.created_at,
          updatedAt: h.updated_at,
          quads,
        });
        written++;
      }
      if (out.length > 0) pages.set(pageNumber, out);
    }

    // An annotation that came from the file itself and was imported would
    // otherwise be in the result twice: once as it was, once as it is now.
    const remove = new Map<number, Set<number>>();
    const { superseded } = splitEmbedded(await readEmbeddedAnnotations(pdf), saved);
    for (const annotation of superseded) {
      for (const id of annotation.sourceIds) {
        const objectNumber = /^(\d+)R/.exec(id)?.[1];
        if (!objectNumber) continue;
        const set = remove.get(annotation.pageNumber) ?? new Set<number>();
        set.add(Number(objectNumber));
        remove.set(annotation.pageNumber, set);
      }
    }

    const bytes = await writeAnnotatedPdf(data, pages, { remove });
    return { bytes, fileName, written, skipped };
  } finally {
    opened.close();
  }
}

/** Build the annotated PDF and hand it to the browser as a download. */
export async function downloadAnnotatedPdf(docId: string, highlights?: Highlight[]): Promise<AnnotatedPdf> {
  const result = await buildAnnotatedPdf(docId, highlights);
  const url = URL.createObjectURL(new Blob([result.bytes as BlobPart], { type: "application/pdf" }));
  const a = document.createElement("a");
  a.href = url;
  a.download = result.fileName;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
  return result;
}
