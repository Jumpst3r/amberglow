import { useEffect, useRef } from "react";
import type { PdfDocument, TextContent } from "../components/pdf/types";

/** Pages extracted before yielding back to the event loop. */
const BATCH_SIZE = 8;

export interface ExtractedPageText {
  pageIndex: number;
  textContent: TextContent;
  /** The page's size in PDF units, which is what the text items are positioned in. */
  pageWidth: number;
  pageHeight: number;
}

/** Resolve when the browser is next idle (or on the next task, where idle isn't available). */
function yieldToBrowser(): Promise<void> {
  return new Promise((resolve) => {
    const ric = (window as unknown as {
      requestIdleCallback?: (cb: () => void, opts?: { timeout: number }) => number;
    }).requestIdleCallback;
    if (ric) ric(() => resolve(), { timeout: 200 });
    else setTimeout(resolve, 0);
  });
}

/**
 * Extract the text content of every page of a loaded PDF, in the background.
 *
 * The viewer only renders the pages near the viewport (see VirtualPageList), so
 * page text can no longer come from `onGetTextSuccess` alone — search, the cited
 * chunk highlight and saved highlights all need text for pages that have never
 * been painted. Text extraction touches no canvas, so it costs no GPU memory.
 *
 * `onPages` is called per batch and is read from a ref, so passing an inline
 * callback doesn't restart extraction.
 *
 * `firstPage` (1-based) is extracted and delivered on its own before anything
 * else, and the rest follow outwards from it. A citation jump can't start
 * until the cited page's text is in, and reading the document in order made a
 * passage on page 20 wait for the nineteen pages before it.
 */
export function usePdfDocumentText(
  pdf: PdfDocument | null,
  onPages: (pages: ExtractedPageText[]) => void,
  firstPage?: number,
) {
  const onPagesRef = useRef(onPages);
  onPagesRef.current = onPages;

  useEffect(() => {
    if (!pdf) return;
    let cancelled = false;

    (async () => {
      const first = firstPage !== undefined && Number.isInteger(firstPage) && firstPage >= 1 && firstPage <= pdf.numPages
        ? firstPage
        : null;
      // After it, outwards from it: when the quote isn't on the page the source
      // names, it is nearly always on the one before or after.
      const order: number[] = [];
      if (first === null) {
        for (let pageNumber = 1; pageNumber <= pdf.numPages; pageNumber++) order.push(pageNumber);
      } else {
        order.push(first);
        for (let d = 1; first + d <= pdf.numPages || first - d >= 1; d++) {
          if (first + d <= pdf.numPages) order.push(first + d);
          if (first - d >= 1) order.push(first - d);
        }
      }
      let batch: ExtractedPageText[] = [];
      for (let i = 0; i < order.length; i++) {
        const pageNumber = order[i];
        if (cancelled) return;
        try {
          const page = await pdf.getPage(pageNumber);
          const textContent = await page.getTextContent();
          // Unscaled, so the caller can convert item coordinates to whatever
          // width its surface happens to be drawing the page at.
          const viewport = page.getViewport({ scale: 1 });
          batch.push({
            pageIndex: pageNumber - 1,
            textContent: textContent as unknown as TextContent,
            pageWidth: viewport.width,
            pageHeight: viewport.height,
          });
        } catch {
          // A page whose text stream won't parse simply contributes no items.
        }
        if (cancelled) return;
        if (batch.length >= BATCH_SIZE || pageNumber === first || i === order.length - 1) {
          if (batch.length > 0) onPagesRef.current(batch);
          batch = [];
          await yieldToBrowser();
        }
      }
    })();

    return () => { cancelled = true; };
  }, [pdf, firstPage]);
}
