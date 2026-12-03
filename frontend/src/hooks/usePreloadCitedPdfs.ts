import { useEffect } from "react";
import { preloadPdf } from "../lib/pdfCache";
import type { CitationItem, Source } from "../types/conversation";

/**
 * Background-preloads the PDFs of every cited document so that clicking a
 * citation opens the viewer instantly. Runs as citations resolve (including
 * incrementally while an answer streams); the pdfCache dedupes per docId.
 */
export function usePreloadCitedPdfs(citedItems: CitationItem[], sources: Source[]) {
  useEffect(() => {
    // The viewer's own code is split out of the answer page; fetch it with the
    // first citation so opening one waits on neither the code nor the file.
    if (citedItems.length > 0) void import("../components/PdfViewer");
    const seen = new Set<string>();
    for (const ci of citedItems) {
      const src = sources[ci.sourceIndex - 1];
      // A paper research found outside the library has no PDF here.
      if (src && !src.external && !seen.has(src.doc_id)) {
        seen.add(src.doc_id);
        preloadPdf(src.doc_id);
      }
    }
  }, [citedItems, sources]);
}
