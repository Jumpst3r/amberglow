import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { pdfjs } from "react-pdf";

import type { PdfDocument } from "../components/pdf/types";
import { showAnnoToast } from "../components/pdf/annoToast";
import type { Highlight } from "../lib/highlights";
import {
  readEmbeddedAnnotations,
  saveImportedAnnotations,
  splitEmbedded,
  type EmbeddedAnnotation,
} from "../lib/pdfAnnotations";

/**
 * Annotations that came inside the PDF file itself.
 *
 * A paper marked up elsewhere (Acrobat, Preview, a tablet) arrives with its
 * highlights baked into the file: the page draws them, but they can't be
 * clicked, edited, searched or exported with the rest. This finds them, offers
 * to bring them in as the reader's own, and once they are in, stops the page
 * drawing the baked copy underneath the live one.
 */

interface AnnotationStorage {
  setValue(key: string, value: Record<string, unknown>): void;
  remove(key: string): void;
}
type PageProxy = Awaited<ReturnType<PdfDocument["getPage"]>>;

const prepared = new WeakSet<object>();

/**
 * Make a loaded document honour per-annotation visibility.
 *
 * pdf.js can leave individual annotations out of a page's drawing, but only
 * reads the list of which when a page is rendered in its "storage" mode;
 * react-pdf always asks for the plain mode. Wrapping `render` on each page as
 * it is handed out is the one place that choice can be changed.
 */
export function prepareEmbeddedHiding(pdf: PdfDocument): void {
  if (prepared.has(pdf)) return;
  prepared.add(pdf);
  const storageMode = pdfjs.AnnotationMode?.ENABLE_STORAGE;
  if (storageMode === undefined) return;
  const getPage = pdf.getPage.bind(pdf);
  const wrapped = new WeakSet<object>();
  pdf.getPage = (async (pageNumber: number) => {
    const page = await getPage(pageNumber);
    if (!wrapped.has(page)) {
      wrapped.add(page);
      const render = page.render.bind(page);
      page.render = ((params: Parameters<PageProxy["render"]>[0]) =>
        render({ ...params, annotationMode: storageMode })) as PageProxy["render"];
    }
    return page;
  }) as PdfDocument["getPage"];
}

function setHidden(pdf: PdfDocument, hide: Set<string>, shown: Set<string>): void {
  const storage = (pdf as unknown as { annotationStorage?: AnnotationStorage }).annotationStorage;
  if (!storage) return;
  try {
    for (const id of hide) storage.setValue(id, { noView: true });
    for (const id of shown) storage.remove(id);
  } catch {
    // The baked copy stays visible under the live one: untidy, not broken.
  }
}

const dismissedKey = (docId: string) => `anno-embedded-dismissed:${docId}`;

function readDismissed(docId: string): boolean {
  try { return localStorage.getItem(dismissedKey(docId)) === "1"; } catch { return false; }
}

interface Args {
  docId: string;
  /** The inline viewer's document: the one that is scanned. */
  pdf: PdfDocument | null;
  highlights: Highlight[];
  onImported: (created: Highlight[]) => void;
}

export function useEmbeddedAnnotations({ docId, pdf, highlights, onImported }: Args) {
  const [embedded, setEmbedded] = useState<EmbeddedAnnotation[]>([]);
  const [dismissed, setDismissed] = useState(() => readDismissed(docId));
  const [progress, setProgress] = useState<{ done: number; total: number } | null>(null);
  // Every loaded copy of the document (the inline pane's and reading mode's).
  const documentsRef = useRef<Set<PdfDocument>>(new Set());
  const hiddenRef = useRef<Set<string>>(new Set());
  /** Bumped when the set of hidden annotations changes, so drawn pages are drawn again. */
  const [renderEpoch, setRenderEpoch] = useState(0);

  useEffect(() => {
    setEmbedded([]);
    setProgress(null);
    setDismissed(readDismissed(docId));
    hiddenRef.current = new Set();
    documentsRef.current = new Set();
  }, [docId]);

  useEffect(() => {
    if (!pdf) return;
    let cancelled = false;
    readEmbeddedAnnotations(pdf, () => cancelled)
      .then((found) => { if (!cancelled) setEmbedded(found); })
      .catch(() => { /* a file whose annotations can't be read simply offers none */ });
    return () => { cancelled = true; };
  }, [pdf]);

  const { fresh, superseded } = useMemo(() => splitEmbedded(embedded, highlights), [embedded, highlights]);

  // Stop drawing the baked copy of anything the reader now has as their own.
  useEffect(() => {
    const next = new Set(superseded.flatMap((a) => a.sourceIds));
    const prev = hiddenRef.current;
    const added = new Set([...next].filter((id) => !prev.has(id)));
    const removed = new Set([...prev].filter((id) => !next.has(id)));
    if (added.size === 0 && removed.size === 0) return;
    hiddenRef.current = next;
    for (const doc of documentsRef.current) setHidden(doc, added, removed);
    setRenderEpoch((n) => n + 1);
  }, [superseded]);

  /** Call from each `<Document onLoadSuccess>` before its pages render. */
  const registerDocument = useCallback((doc: PdfDocument) => {
    prepareEmbeddedHiding(doc);
    documentsRef.current.add(doc);
    setHidden(doc, hiddenRef.current, new Set());
  }, []);

  const onImportedRef = useRef(onImported);
  onImportedRef.current = onImported;
  const freshRef = useRef(fresh);
  freshRef.current = fresh;

  const importAll = useCallback(async () => {
    const list = freshRef.current;
    if (list.length === 0 || progress) return;
    setProgress({ done: 0, total: list.length });
    const created = await saveImportedAnnotations(docId, list, (done, total) => setProgress({ done, total }));
    setProgress(null);
    if (created.length > 0) onImportedRef.current(created);
    const failed = list.length - created.length;
    if (created.length === 0) showAnnoToast("Couldn't import the annotations. You may only have read access to this paper.", { tone: "error", duration: 6000 });
    else showAnnoToast(failed > 0
      ? `Imported ${created.length} of ${list.length} annotations.`
      : `Imported ${created.length} annotation${created.length === 1 ? "" : "s"}. They're yours to edit now.`);
  }, [docId, progress]);

  const dismiss = useCallback(() => {
    setDismissed(true);
    try { localStorage.setItem(dismissedKey(docId), "1"); } catch { /* private mode */ }
  }, [docId]);

  // The offer waits for the highlight list to settle: it loads after the PDF
  // does, and until it has, every imported annotation looks like a new one.
  const [settled, setSettled] = useState(false);
  useEffect(() => {
    setSettled(false);
    if (fresh.length === 0) return;
    const timer = window.setTimeout(() => setSettled(true), 1200);
    return () => window.clearTimeout(timer);
  }, [fresh.length, docId]);

  return {
    /** Annotations in the file the reader doesn't have yet. */
    freshCount: fresh.length,
    /** Whether to show the offer to import them. */
    offerImport: (settled && !dismissed && fresh.length > 0) || progress !== null,
    progress,
    importAll,
    dismiss,
    registerDocument,
    renderEpoch,
    /** pdf.js ids of baked annotations that are no longer drawn. */
    hiddenIds: hiddenRef.current,
  };
}
