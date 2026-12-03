import { showAnnoToast } from "../../components/pdf/annoToast";
import type { Highlight } from "../highlights";

/**
 * Download a paper with its annotations written in, reporting how it went.
 *
 * The PDF tooling (a writer, and pdf.js to find where each mark sits on the
 * page) is only fetched when this is first called, so the menus that offer the
 * download don't carry it.
 */
export async function downloadPdfWithAnnotations(docId: string, highlights?: Highlight[]): Promise<void> {
  showAnnoToast("Preparing the annotated PDF…", { busy: true });
  try {
    const { downloadAnnotatedPdf } = await import("./index");
    const result = await downloadAnnotatedPdf(docId, highlights);
    const count = `${result.written} annotation${result.written === 1 ? "" : "s"}`;
    if (result.written === 0 && result.skipped === 0) showAnnoToast("Downloaded. This paper has no annotations yet.");
    else if (result.skipped > 0) showAnnoToast(`Downloaded with ${count}. ${result.skipped} couldn't be placed on the page.`);
    else showAnnoToast(`Downloaded with ${count}.`);
  } catch (err) {
    const protectedPdf = err instanceof Error && err.name === "ProtectedPdfError";
    showAnnoToast(protectedPdf ? err.message : "Couldn't build the annotated PDF. The original is still available.", { tone: "error", duration: 6000 });
  }
}
